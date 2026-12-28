// Composer sends and outbox delivery.
  // topicNotes are the board's non-empty topic notes. A send carries them
  // as its topics, which the delivered message's answer block lists after
  // the item answers; they are no item's answer, so they are no answer
  // chip, and renderChips shows each as a topic-note chip.
  function topicNotes() {
    return window.WsBoardNotes ? window.WsBoardNotes.topics().map(function (entry) {
      return { topic: entry.topic, value: entry.note, voiceInput: !!entry.voiceInput };
    }) : [];
  }
  // Protection owns enabling Apply and the held-return handoff. Both stay
  // private to this closure; decoding itself needs no Desktop capability.
  function windowCaptureProtectionReady() {
    return !!(draftLoaded && draftCaptureDB && !draftCaptureReadFailed && !draftDetached);
  }
  function restoreWindowCaptureHeld(list, unsavedMemory) {
    if (!(unsavedMemory ? draftLoaded && !draftDetached : windowCaptureProtectionReady())) {
      noteWarn(wsT("js.send.fail", "window capture recovery unavailable"));
      return null;
    }
    return list;
  }
  // Reconstruct only canonical groups whose image belongs to this response.
  // The window wrapper deliberately remains narrow for protected storage.
  function returnedCaptureSlots(res) {
    if (!res || typeof res !== "object" || typeof res.text !== "string") return [];
    var images = Array.isArray(res.images) ? res.images : [], nums = Array.isArray(res.nums) ? res.nums : [];
    if (res.text.length > 65536 || images.length > 8 || nums.length > 8 ||
        (res.nums !== undefined && (!Array.isArray(res.nums) || nums.length !== images.length ||
          nums.some(function (n) { return typeof n !== "number" || !Number.isSafeInteger(n) || n <= 0 || n > 999999; })))) return [];
    var out = [], offset = 0;
    parseCaptureMessage(res.text).forEach(function (part) {
      var start = offset;
      offset += part.text.length;
      var c = part.capture;
      if (!c) {
        if (!part.opaque && window.WsCaptureSerialization) {
          window.WsCaptureSerialization.returnedWindowCaptureSlots(Object.assign({}, res, { text: part.text })).forEach(function (block) {
            out.push(Object.assign({}, block, { start: start + block.start, end: start + block.end }));
          });
        }
        return;
      }
      var slots = [];
      if (c.image !== null) {
        images.forEach(function (_, i) { if ((nums[i] || i + 1) === c.image) slots.push(i); });
        if (slots.length !== 1 || typeof images[slots[0]] !== "string" || !images[slots[0]]) return;
      }
      var capture = { card: c.card, rect: Object.assign({}, c.rect), image: c.image,
        raster: c.raster === "attached" ? "ok" : c.raster, lineage: null,
        lineageState: c.lineageState === null ? "none" : c.lineageState, note: c.note };
      if (c.path !== undefined) capture.path = c.path;
      if (c.dom !== null) capture.projection = Object.assign({ v: 1 }, c.dom);
      out.push({ start: start, end: offset, capture: capture, imageSlots: slots });
    });
    return out.sort(function (a, b) { return a.start - b.start; });
  }
  function returnedWindowCaptureSlots(res) {
    return returnedCaptureSlots(res).filter(function (block) { return block.capture.card === "window"; });
  }
  function hasWindowCapture(value) {
    if (!value || typeof value !== "object") return false;
    var rows = (value.inline && Array.isArray(value.inline.capsules) ? value.inline.capsules : []).concat(Array.isArray(value.capsules) ? value.capsules : []);
    if (rows.some(function (r) { return r && r.kind === "capture" && r.payload && r.payload.capture && r.payload.capture.card === "window"; })) return true;
    // Keep this recognizer classic: cancellation must choose protected storage
    // even without generated modules or when an image is no longer available.
    var text = typeof value.text === "string" ? value.text : "";
    var parts = parseCaptureMessage(text);
    if (parts.some(function (part) { return part.capture && part.capture.card === "window"; })) return true;
    var at = 0, opaque = [];
    parts.forEach(function (part) {
      if (part.opaque || part.capture) opaque.push([at, at + part.text.length]);
      at += part.text.length;
    });
    var pattern = /^Window capture v1 \(([1-9][0-9]{0,4})x([1-9][0-9]{0,4}) at (0|[1-9][0-9]{0,4}),(0|[1-9][0-9]{0,4}) css px\) (?:\[Image #([1-9][0-9]{0,5})\]|\[raster omitted: image removed\])\nNote \(JSON\): ([^\n]*)\nContext \(JSON\): ([^\n]*)\nEnd window capture v1(?=\n|$)/gm, m;
    while ((m = pattern.exec(text))) {
      if (opaque.some(function (range) { return range[0] < m.index + m[0].length && range[1] > m.index; })) continue;
      if (m[6].length > 6 * 65536 || m[7].length > 16384 || [1,2,3,4].some(function (i) { return +m[i] > 16384; })) continue;
      try {
        var note = JSON.parse(m[6]), context = JSON.parse(m[7]);
        var encode = function (v) { return JSON.stringify(v).replace(/"(?:\\.|[^"\\])*"/g, function (part) { return part.replace(/[\u005b<\u2028\u2029]/g, function (c) { return "\\u" + c.charCodeAt(0).toString(16).padStart(4, "0"); }); }); };
        if (typeof note !== "string" || note.length > 65536 || encode(note) !== m[6] ||
            !context || context.v !== 1 || ["main", "secondary"].indexOf(context.source) < 0 ||
            !Array.isArray(context.hits) || context.hits.length > 40 || !Array.isArray(context.nodes) || context.nodes.length > 520 ||
            typeof context.partial !== "boolean" || typeof context.truncated !== "boolean") continue;
        if (encode({ v: 1, source: context.source, hits: context.hits, nodes: context.nodes, partial: context.partial, truncated: context.truncated }) === m[7]) return true;
      } catch (_) {}
    }
    return false;
  }
  function composerWindowSendError(opts) {
    var rows = inlineRows("capture").filter(function (r) { return r.payload && r.payload.capture && r.payload.capture.card === "window"; });
    var flattened = hasWindowCapture({ text: ctext.value });
    if (!rows.length && !flattened) return "";
    var command = window.WsCapsules && window.WsCapsules.command(ctext);
    if (cmdSel || command || /^\s*\/(?:sleep|insights|alarm|computer-use)(?:\s|$)/i.test(ctext.value)) return wsT("js.cmd.images");
    if (flattened || !windowCaptureProtectionReady() || !window.WsCaptureSerialization || !inlineEditor()) return wsT("js.send.fail", "window capture unavailable");
    for (var i = 0; i < rows.length; i++) {
      var c = boundedCapture(rows[i].payload.capture);
      if (!c || !captureBlock(c) || c.image !== null && !imgs.some(function (p) { return p.n === c.image; })) return wsT("js.send.fail", "invalid window capture");
      // Preserve the protected note's send limit when envelope escaping is
      // smaller than its JSON representation. Refuse without clearing the draft.
      if (encodeUTF8(window.WsCaptureSerialization.captureJSON(c.note)).length > TEXTREF_MAX_BYTES) return wsT("js.send.fail", "window capture note too large");
    }
    return "";
  }
  // Classic and synchronous: restored drafts need no preview-module import.
  function captureSingleLine(value, cap) {
    return typeof value === "string" ? value.replace(/[\s\x00-\x1f\x7f-\x9f]+/g, " ").trim().slice(0, cap) : "";
  }
  function captureSegment(value) {
    return captureSingleLine(value, Infinity).split(".").slice(0, 4).join(".").slice(0, 120);
  }
  function boundedCapture(raw) {
    if (raw && raw.card === "window") return window.WsCaptureSerialization ? window.WsCaptureSerialization.boundedWindowCapture(raw) : null;
    if (!raw || typeof raw !== "object" || (raw.card !== "image" && raw.card !== "frame")) return null;
    var path = typeof raw.path === "string" ? raw.path.replace(/[\x00-\x1f\x7f-\x9f\u2028\u2029]/g, "").slice(0, 4096) : "";
    if (!/^(?:\/|[A-Za-z]:[\\/]|\\\\)/.test(path)) return null;
    var r = raw.rect;
    if (!r || !["x", "y", "width", "height"].every(function (k) { return Number.isSafeInteger(r[k]) && r[k] >= 0; }) || !r.width || !r.height) return null;
    var lineage = null, l = raw.lineage;
    if (l && typeof l === "object" && typeof l.target === "string") {
      var target = captureSegment(l.target);
      if (target) lineage = { chain: (Array.isArray(l.chain) ? l.chain : []).filter(function (v) { return typeof v === "string"; })
        .map(captureSegment).filter(Boolean).slice(-12), target: target, text: captureSingleLine(l.text, 200) };
    }
    var image = Number.isSafeInteger(raw.image) && raw.image > 0 && raw.image <= 999999 ? raw.image : null;
    var raster = image ? "ok" : ["ok", "browser-fallback", "older-shell", "secondary-window", "unavailable", "capture-failed", "image-removed"].indexOf(raw.raster) >= 0 ? raw.raster : "capture-failed";
    var out = { path: path, card: raw.card, rect: { x: r.x, y: r.y, width: r.width, height: r.height }, image: image, raster: raster,
      lineage: raw.card === "frame" ? lineage : null, lineageState: raw.card === "image" ? "none" : ["ok", "empty", "timeout", "unavailable"].indexOf(raw.lineageState) >= 0 ? raw.lineageState : "unavailable",
      note: typeof raw.note === "string" ? raw.note.replace(/\r\n?/g, "\n").trim() : "" };
    if (raw.card === "frame") {
      var projection = validCaptureProjection(raw.projection);
      if (projection) out.projection = projection;
    }
    if (raw.card === "frame" && window.WsCaptureSerialization) {
      var context = window.WsCaptureSerialization.boundedCaptureContext(raw.context, "frame");
      if (context) out.context = context;
    }
    return out;
  }
  function captureBlock(payload) {
    var c = boundedCapture(payload);
    if (!c) return "";
    var projection = c.card === "image" ? null : validCaptureProjection(c.projection);
    if (!projection && c.card === "frame") projection = legacyLineageProjection(c.lineage);
    var dom = null;
    if (projection) {
      dom = Object.assign({}, projection);
      delete dom.v;
    }
    var wire = { card: c.card, rect: c.rect, image: c.image,
      raster: c.image !== null ? "attached" : c.card === "window" ? "image-removed" : c.raster === "browser-fallback" ? "unavailable" : c.raster,
      lineageState: c.card === "image" ? null : dom ? "ok" : ["empty", "timeout", "unavailable"].indexOf(c.lineageState) >= 0 ? c.lineageState : "unavailable",
      dom: dom, note: c.card === "window" ? c.note.replace(/\r\n?/g, "\n") : c.note.replace(/\r\n?/g, "\n").trim() };
    if (c.card !== "window") wire.path = c.path;
    return captureEnvelope(wire);
  }

  function inlineSend() {
    var win = typeof window !== "undefined" ? window : null;
    var strip = win && win.WsInput && win.WsInput.stripMentions;
    function sendSel(s) {
      return s && strip && s.commentMentions && s.commentMentions.length ? Object.assign({}, s, { comment: strip(s.comment, s.commentMentions) }) : s;
    }
    var edit = inlineEditor(), rows = edit.ordered(), raw = ctext.value, notes = rows.filter(function (r) { return r.kind === "topic-note"; }).map(function (r) {
      var p = r.payload || {}, ref = p.noteKey || r.key, meta = boardNoteMeta(ref), entry = topicNote(meta.key);
      return { key: meta.key, kind: meta.kind, topic: p.topic || meta.wireTopic || r.key, boardTopic: p.boardTopic || meta.topic, id: p.panel || meta.id || "", value: p.note, voiceInput: !!(entry && entry.voiceInput) };
    }), said = [], picks = [], consoles = [], usedSelections = {}, at = 0, text = "", handoff = "", handoffGist = "";
    var hasProse = false, invalidCapture = false;
    rows.forEach(function (r) { if (raw.slice(at, r.start).trim()) hasProse = true; at = r.end; });
    if (raw.slice(at).trim()) hasProse = true;
    at = 0;
    rows.forEach(function (r) {
      text += raw.slice(at, r.start);
      var p = r.payload || {}, anchor = raw.slice(r.start, r.end);
      if (r.kind === "answer" || r.kind === "topic-note") {
        if (hasProse || rows.some(function (x) { return x.kind !== "answer" && x.kind !== "topic-note" && x.kind !== "handoff"; })) text += anchor;
      } else if (r.kind === "handoff") {
        // The card travels as router_card_id; its anchor is never text.
        if (!handoff) { handoff = handoffCardOf(r); handoffGist = handoff ? handoffGistOf(r) : ""; }
      } else if (r.kind === "capture") {
        var block = captureBlock(p.capture);
        if (block) text += "\n\n" + block + "\n\n";
        else if (p.capture && p.capture.card === "window") invalidCapture = true;
      } else if (r.kind === "mention" && p.selectionKey) {
        var s = bselections.filter(function (x) { return x.key === p.selectionKey; })[0] || p.selection;
        if (s) { text += "\n\n" + selectionBlock(sendSel(s)) + "\n\n"; usedSelections[p.selectionKey] = true; }
      } else {
        text += anchor;
        if (r.kind === "mention" && p.mention) said.push(p.mention);
        if (r.kind === "pick" && p.pick) picks.push(p.pick);
        if (r.kind === "console" && p.console) consoles.push(p.console);
      }
      at = r.kind === "handoff" && raw.charAt(r.end) === " " ? r.end + 1 : r.end;
    });
    text += raw.slice(at);
    var legacy = bselections.filter(function (s) { return !usedSelections[s.key]; }).map(sendSel);
    return Object.assign(invalidCapture ? { invalidCapture: true } : {}, { text: selectionPrefix(legacy) + text.replace(/^(?:[ \t]*\r?\n)+|\s+$/g, ""), notes: notes, mentions: said.concat(bmentions), picks: picks.concat(wpicks), consoles: consoles.concat(wconsoles), handoff: handoff, handoffGist: handoffGist });
  }
  // Flush intent lives only until this session's sends are acknowledged.
  var composerFlush = null;
  function cancelComposerFlush() { composerFlush = null; }
  if (typeof onSessionReset === "function") onSessionReset(cancelComposerFlush);
  function composerHasDraft() {
    return !!(ctext.value.trim() || cmdSel || chipList().length || topicNotes().length ||
      bselections.length || bmentions.length || closeRequests.length || stagedActions.length || wpicks.length ||
      wconsoles.length || imgs.length || (typeof textRefs !== "undefined" && textRefs.length) ||
      (typeof textFiles !== "undefined" && textFiles.length) || binFiles.length);
  }
  function sendAndSteerAll() {
    if (composerFlush) return;
    commitOpenMention();
    var draft = composerHasDraft();
    if (!liveMode || !composerCanSteer()) { if (draft) sendMessage(); return; }
    if (!draft && !outboxUnsent()) {
      if (doc.querySelectorAll("#r-convlive [data-steer]").length) steerAllHeld(steerAllBtn);
      return;
    }
    composerFlush = { rid: rid, draft: draft, sending: false, steerSent: false, steerFallback: false, steerDeclined: false, heldBefore: outbox.some(function (m) { return !m.acked && !(m.body && m.body.steer); }), preSteered: null };
    pumpComposerFlush();
  }
  function pumpComposerFlush() {
    var pending = composerFlush;
    if (!pending) return;
    if (pending.rid !== rid || !liveMode || outbox.some(function (m) { return !m.acked && m.paused; })) {
      cancelComposerFlush(); return;
    }
    if (!composerCanSteer()) {
      if (pending.sending) return;
      var hadDraft = pending.draft;
      cancelComposerFlush();
      if (hadDraft) sendMessage();
      return;
    }
    if (pending.sending || outboxUnsent()) return;
    if (pending.draft && !pending.preSteered && (pending.heldBefore || pending.steerFallback || doc.querySelectorAll("#r-convlive [data-steer]").length)) {
      // Promotion rewrites inbox timestamps, so older held sends must settle first.
      pending.preSteered = Array.prototype.slice.call(doc.querySelectorAll("#r-convlive [data-steer]"));
      pending.sending = true;
      steerAllHeld(steerAllBtn, function (ok) {
        if (composerFlush !== pending) return;
        pending.sending = false;
        if (!ok) { cancelComposerFlush(); return; }
        pending.steerFallback = false;
        pumpComposerFlush();
      });
      return;
    }
    if (pending.draft) {
      pending.sending = true;
      sendMessage(function (accepted) {
        if (composerFlush !== pending) return;
        if (!accepted) { cancelComposerFlush(); return; }
        pending.draft = false;
        pending.sending = false;
        pumpComposerFlush();
      }, { steer: true });
      return;
    }
    cancelComposerFlush();
    if (pending.steerDeclined) return;
    if ((pending.routed || pending.steerSent) && !pending.steerFallback) {
      if (Array.prototype.some.call(doc.querySelectorAll("#r-convlive [data-steer]"), function (btn) { return !pending.preSteered || pending.preSteered.indexOf(btn) < 0; })) steerAllHeld(steerAllBtn);
      return;
    }
    // The message acknowledgement can precede its SSE-held bubble.
    steerAllHeld(steerAllBtn);
  }
  var studioSendPending = false;
  function sendMessage(done, opts) {
    // The flush owns this draft until promotion settles; Enter must not consume it.
    function reserved() {
      return typeof composerFlush !== "undefined" && composerFlush && composerFlush.draft && !(opts && opts.steer);
    }
    if (reserved()) { if (done) done(false); return; }
    var origin = typeof rid === "undefined" ? null : rid;
    var epoch = typeof composerInputEpoch === "undefined" ? null : composerInputEpoch;
    function run() {
      if (reserved()) { if (done) done(false); return; }
      if ((origin !== null && origin !== rid) || (epoch !== null && epoch !== composerInputEpoch)) return;
      var before = typeof deliverySequence === "number" ? deliverySequence : 0;
      sendMessageNow(opts);
      if (done) done(deliverySequence !== before);
    }
    // Only Studio waits. Ordinary composer sends remain synchronous.
    if (typeof location === "undefined" || !/(?:^|[?&])studio=1(?:&|$)/.test(location.search || "")) return run();
    if (studioSendPending) { if (done) done(false); return; }
    studioSendPending = true;
    var timer;
    var deadline = new Promise(function (_, reject) {
      timer = setTimeout(function () { reject(new Error("Studio save timed out after 5 seconds")); }, 5000);
    });
    Promise.race([deadline, import("/s/companion-rig-studio-author.mjs").then(function (author) {
      return author.requestStudioBeforeSend();
    })]).then(function () {
      run();
    }).catch(function (error) {
      if (done) done(false);
      var message = error && error.message || "Studio save failed";
      noteWarn(message);
      try { window.parent.postMessage({ wsCompanionCompact: "save-error", error: message }, location.origin); } catch (_) {}
    }).finally(function () { clearTimeout(timer); studioSendPending = false; });
  }
  function sendMessageNow(opts) {
    if (restoring || draftStore && !draftLoaded) return;
    var comp = (typeof $ === "function" ? $("composer") : (typeof doc !== "undefined" && doc && typeof doc.getElementById === "function" ? doc.getElementById("composer") : null));
    if (comp && comp.hasAttribute && comp.hasAttribute("data-voice-locked")) return;
    commitOpenMention();
    var windowError = composerWindowSendError(opts);
    if (windowError) { noteWarn(windowError); return; }
    if (!opts || !opts.computerUsePlain) {
    var sleepInline = !cmdSel && window.WsCapsules && window.WsCapsules.command(ctext);
    if (binFiles.length) {
      if (sleepInline || cmdSel && typeof cmdSel.args !== "string" ||
          /^(?:sleep|insights|alarm|computer-use)$/.test(cmdSel && cmdSel.name) ||
          /^\s*\/(?:sleep|insights|alarm|computer-use)(?:\s|$)/i.test(ctext.value)) {
        noteWarn(wsT("js.cmd.files")); return;
      }
    }
    if (composerComputerUseIntercept(sleepInline, opts)) return;
    if ((!cmdSel && ctext.value.trim() === "/sleep") ||
        (cmdSel && cmdSel.name === "sleep" && !(cmdSel.args || ctext.value).trim()) ||
        (sleepInline && sleepInline.name === "sleep" && !sendText().slice(sleepInline.end).trim())) {
      composerSleepInvoke(); return;
    }
    // /insights never reaches the agent, with or without trailing text.
    if ((cmdSel && cmdSel.name === "insights") || (sleepInline && sleepInline.name === "insights") ||
        (!cmdSel && /^\s*\/insights(?:\s[\s\S]*)?$/i.test(ctext.value))) {
      composerInsightsInvoke(); return;
    }
    if (typeof composerAlarmInvoke === "function") {
      if (cmdSel && cmdSel.name === "alarm") {
        var alarmCmdArgs = typeof cmdSel.args === "string" && cmdSel.args ? cmdSel.args + (ctext.value ? " " + ctext.value : "") : ctext.value;
        composerAlarmInvoke(alarmCmdArgs); return;
      }
      if (sleepInline && sleepInline.name === "alarm") {
        composerAlarmInvoke(sendText().slice(sleepInline.end)); return;
      }
      if (!cmdSel) {
        var alarmMatch = /^\s*\/alarm(?:\s([\s\S]*))?$/i.exec(ctext.value);
        if (alarmMatch) { composerAlarmInvoke(alarmMatch[1] || ""); return; }
      }
    }
    // A first-character `!` is a command for the daemon's composer-exec
    // route, taken before any trimming or message assembly.
    if (cexecSend()) return;
    }
    var inline = !(opts && opts.computerUsePlain) && !cmdSel && window.WsCapsules && window.WsCapsules.command(ctext);
    // A command waits until the queued messages before it are held, so the
    // inbox keeps the order typed.
    if ((cmdSel || inline) && outboxInFlight()) return;
    if (cmdSel) { sendCommand(); return; }
    if (inline) { sendInlineCommand(inline); return; }
    var win = typeof window !== "undefined" ? window : null;
    var strip = win && win.WsInput && win.WsInput.stripMentions;
    function sendSel(s) {
      return s && strip && s.commentMentions && s.commentMentions.length ? Object.assign({}, s, { comment: strip(s.comment, s.commentMentions) }) : s;
    }
    var groups = bselections.slice(), inlineData = inlineEditor() ? inlineSend() : null;
    if (inlineData && inlineData.invalidCapture) { noteWarn(wsT("js.send.fail", "invalid window capture")); return; }
    var t = inlineData ? inlineData.text : selectionPrefix(groups.map(sendSel)) + sendText().replace(/^(?:[ \t]*\r?\n)+|\s+$/g, ""), list = chipList(), notes = inlineData ? inlineData.notes : topicNoteEntries(), said = inlineData ? inlineData.mentions : bmentions.slice();
    var committed = {};
    groups.forEach(function (s) { s.images.forEach(function (n) { committed[n] = true; }); });
    var owned = allNums();
    var pics = imgs.filter(function (p) { return owned[p.n] && (!mpend || (mpend.images || []).indexOf(p.n) < 0 || committed[p.n]); });
    var wp = inlineData ? inlineData.picks : wpicks.slice(), wc = inlineData ? inlineData.consoles : wconsoles.slice();
    var closing = closeRequests.map(function (r) { return { ref: r, topic: r.topic, reason: strip && r.mentions && r.mentions.length ? strip(r.reason, r.mentions) : r.reason }; });
    var staged = validStagedActions(stagedActions);
    var txtAttachments = typeof textRefs !== "undefined" ? textRefs.slice() : [];
    var sendFiles = textFiles.concat(binFiles);
    var handoff = inlineData && inlineData.handoff || "";
    if (!t && !handoff && !list.length && !pics.length && !txtAttachments.length && !sendFiles.length && !notes.length && !said.length && !wp.length && !wc.length && !closing.length && !staged.length) { noteWarn(wsT("js.send.empty")); return; }
    if (pics.some(function (p) { return !p.ref && !p.blob && p.data === null; })) { noteWarn(wsT("js.send.reading")); return; }
    var plannedBytes = null;
    if (typeof planSendTextBudget === "function") {
      var budget = planSendTextBudget(t, said, closing, txtAttachments, sendFiles.length, pics.length);
      if (!budget.ok) {
        if (budget.reason === "slots") {
          noteWarn(wsT("js.textfile.max", IMG_MAX));
        } else {
          noteWarn(wsT("js.textref.overcap.send", formatTextRefBytes(budget.bytes), formatTextRefBytes(TEXTREF_MAX_BYTES)));
        }
        return;
      }
      plannedBytes = budget.bytes;
      txtAttachments = budget.keptInline;
      if (budget.promoted.length) {
        budget.promoted.forEach(function (r) {
          var raw = encodeUTF8(String(r.body || ""));
          var blob = new Blob([raw], { type: "text/plain;charset=utf-8" });
          sendFiles.push({ id: "", n: r.n, name: "", bytes: raw.length, lines: countTextFileLines(raw), ref: "", blob: blob });
        });
        sendFiles.sort(function (a, b) { return Number(!!a.binary) - Number(!!b.binary) || a.n - b.n; });
      }
    }
    if (sendFiles.length && assetsSkewed) {
      noteWarn(wsT(binFiles.length ? "js.binfile.skew.reload" : "js.textfile.skew.reload"));
      return;
    }
    if (txtAttachments.length && typeof serializeTextRefs === "function") t = serializeTextRefs(t, txtAttachments);
    if (typeof planSendTextBudget !== "function" && typeof checkTextRefCap === "function") {
      var cap = checkTextRefCap(t, said, closing);
      if (cap.over) {
        noteWarn(wsT("js.textref.overcap.send", formatTextRefBytes(cap.bytes), formatTextRefBytes(TEXTREF_MAX_BYTES)));
        return;
      }
    }
    var body = { utcOffsetMinutes: -new Date().getTimezoneOffset(), text: t, chips: list, topics: wireTopicNotes(notes), mentions: said };
    if (typeof boardIncarnation === "string") body.boardIncarnation = boardIncarnation;
    if (opts && opts.steer) body.steer = true;
    // A handoff is a direct Lead follow-up (a steer when sent as one).
    // Its gist prefixes the text (remaining cap only) for daemons that ignore it.
    if (handoff) {
      body.router_card_id = handoff; body.direct_lead = true;
      var gp = handoffGistPrefix(inlineData.handoffGist, t, handoffUsedBytes(t, said, closing, plannedBytes));
      if (gp) body.text = gp + t;
    }
    if (closing.length) body.closeRequests = closing.map(function (r) { return { topic: r.topic, reason: r.reason }; });
    // The title is this page's label. The daemon takes the board token beside it.
    if (staged.length) body.stagedActions = staged.map(function (a) { return { kind: a.kind, topic: a.topic, on: a.on }; });
    if (wp.length) body.picks = wp;
    if (wc.length) body.consoles = wc;
    // The voice marker rides only with real content; alone it never sends.
    recomputeVoiceInput({ skipRender: true, skipDraft: true });
    var hadVoiceInput = !!voiceInput;
    if (hadVoiceInput) body.voiceInput = true;
    var refs = pics.filter(function (p) { return !!p.ref; });
    if (refs.length) {
      body.refs = refs.map(function (p) { return p.ref; });
      body.refNums = refs.map(function (p) { return p.n; });
    }
    sendFiles.forEach(function (f) {
      if (!f.ref) return;
      var key = f.binary ? "fileRefs" : "textFileRefs";
      if (!body[key]) body[key] = [];
      body[key].push({ ref: f.ref, n: f.n, name: f.name || undefined });
    });
    // A send arms only receipt matching for its topics, never a blanket
    // exemption for a concurrent external panel rewrite.
    var ownTopics = [];
    notes.forEach(function (n) { var ot = n.boardTopic || n.topic; if (ot && ownTopics.indexOf(ot) < 0) ownTopics.push(ot); });
    list.forEach(function (c) { var item = boardItem(c.id), topic = item && item.closest("section.topic[data-topic]"); if (topic) ownTopics.push(topicKey(topic)); });
    ownTopics.forEach(function (k) { boardOwn[k] = true; });
    // Save the active draft before handing it off. Its recovery record
    // commits before the POST can start.
    saveDraft();
    var inlineBack = inlineEditor() ? { text: ctext.value, capsules: inlineEditor().snapshot(), selections: bselections.map(function (s) { return { key: s.key, mentions: s.mentions, comment: s.comment, images: s.images, voiceInput: !!s.voiceInput }; }) } : null;
    pics.forEach(dropImg);
    if (typeof textRefs !== "undefined") textRefs = [];
    textFiles = [];
    binFiles = [];
    ctext.value = ""; grow(); clearMentions();
    if (typeof resetAutoMultiline === "function") resetAutoMultiline();
    var sentIds = [], sentHints = Object.create(null);
    list.forEach(function (c) {
      var itemEl = setItem(c.id, null);
      dropChip(c.id, false, true, itemEl);
      sentIds.push(c.id);
      sentHints[c.id] = { openEl: itemEl, staged: null, skipVirtual: true };
    });
    if (sentIds.length && typeof syncWbUpdateItems === "function") syncWbUpdateItems(sentIds, sentHints);
    bmentions = []; bselections = []; closeRequests = []; stagedActions = []; wpicks = []; wconsoles = []; composerVoiceInput = voiceInputDismissed = voiceInput = false;
    notes.forEach(function (n) { clearTopicNote(n.key || n.topic); });
    closeTopicNotes();
    if (typeof boardJsonRetry === "function") boardJsonRetry();
    clearTrash();
    renderChips();
    renderImgs();
    if (typeof clearOwnUnloadJournal === "function") clearOwnUnloadJournal(rid);
    // No toast on success: the held bubble in the conversation, shown on
    // the daemon's OK, is the confirmation.
    outboxAdd({
      body: body, pics: pics, tfiles: sendFiles, own: ownTopics, user: lastUserEntry(),
      back: {
        text: t, chips: list, topics: body.topics,
        noteEntries: notes.map(function (n) { return { key: n.key || "", kind: n.kind || "topic", topic: n.topic, boardTopic: n.boardTopic || n.topic, id: n.id || "", note: n.value.trim(), voiceInput: !!n.voiceInput }; }),
        mentions: said, closeRequests: body.closeRequests, stagedActions: staged.length ? staged : undefined,
        boardIncarnation: staged.length ? boardIncarnation : undefined, picks: wp, consoles: wc, inline: inlineBack, voiceInput: hadVoiceInput, sentAt: Date.now(),
        router_card_id: handoff || undefined
      }
    });
    if (typeof compact !== "undefined" && compact && window.parent && window.parent !== window) {
      try { window.parent.postMessage({ wsCompanionCompact: "user-send", rid: rid || "" }, location.origin); } catch (x) { /* parent gone */ }
    }
  }
