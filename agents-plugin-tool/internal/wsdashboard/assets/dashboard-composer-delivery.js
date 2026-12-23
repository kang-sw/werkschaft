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
    }), said = [], picks = [], consoles = [], usedSelections = {}, at = 0, text = "";
    var hasProse = false, invalidCapture = false;
    rows.forEach(function (r) { if (raw.slice(at, r.start).trim()) hasProse = true; at = r.end; });
    if (raw.slice(at).trim()) hasProse = true;
    at = 0;
    rows.forEach(function (r) {
      text += raw.slice(at, r.start);
      var p = r.payload || {}, anchor = raw.slice(r.start, r.end);
      if (r.kind === "answer" || r.kind === "topic-note") {
        if (hasProse || rows.some(function (x) { return x.kind !== "answer" && x.kind !== "topic-note"; })) text += anchor;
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
      at = r.end;
    });
    text += raw.slice(at);
    var legacy = bselections.filter(function (s) { return !usedSelections[s.key]; }).map(sendSel);
    return Object.assign(invalidCapture ? { invalidCapture: true } : {}, { text: selectionPrefix(legacy) + text.replace(/^(?:[ \t]*\r?\n)+|\s+$/g, ""), notes: notes, mentions: said.concat(bmentions), picks: picks.concat(wpicks), consoles: consoles.concat(wconsoles) });
  }
  // Flush intent lives only until this session's sends are acknowledged.
  var composerFlush = null;
  function cancelComposerFlush() { composerFlush = null; }
  if (typeof onSessionReset === "function") onSessionReset(cancelComposerFlush);
  function composerHasDraft() {
    return !!(ctext.value.trim() || cmdSel || chipList().length || topicNotes().length ||
      bselections.length || bmentions.length || closeRequests.length || wpicks.length ||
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
    var txtAttachments = typeof textRefs !== "undefined" ? textRefs.slice() : [];
    var sendFiles = textFiles.concat(binFiles);
    if (!t && !list.length && !pics.length && !txtAttachments.length && !sendFiles.length && !notes.length && !said.length && !wp.length && !wc.length && !closing.length) { noteWarn(wsT("js.send.empty")); return; }
    if (pics.some(function (p) { return !p.ref && !p.blob && p.data === null; })) { noteWarn(wsT("js.send.reading")); return; }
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
    if (typeof wbOnlyOn === "function" && wbOnlyOn()) body.whiteboard_first = true;
    if (opts && opts.steer) body.steer = true;
    if (closing.length) body.closeRequests = closing.map(function (r) { return { topic: r.topic, reason: r.reason }; });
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
    bmentions = []; bselections = []; closeRequests = []; wpicks = []; wconsoles = []; composerVoiceInput = voiceInputDismissed = voiceInput = false;
    notes.forEach(function (n) { clearTopicNote(n.key || n.topic); });
    closeTopicNotes();
    if (typeof boardJsonRetry === "function") boardJsonRetry();
    clearTrash();
    renderChips();
    renderImgs();
    // No toast on success: the held bubble in the conversation, shown on
    // the daemon's OK, is the confirmation.
    outboxAdd({
      body: body, pics: pics, tfiles: sendFiles, own: ownTopics, user: lastUserEntry(),
      back: {
        text: t, chips: list, topics: body.topics,
        noteEntries: notes.map(function (n) { return { key: n.key || "", kind: n.kind || "topic", topic: n.topic, boardTopic: n.boardTopic || n.topic, id: n.id || "", note: n.value.trim(), voiceInput: !!n.voiceInput }; }),
        mentions: said, closeRequests: body.closeRequests, picks: wp, consoles: wc, inline: inlineBack, voiceInput: hadVoiceInput, sentAt: Date.now()
      }
    });
    if (typeof compact !== "undefined" && compact && window.parent && window.parent !== window) {
      try { window.parent.postMessage({ wsCompanionCompact: "user-send", rid: rid || "" }, location.origin); } catch (x) { /* parent gone */ }
    }
  }
  // --- outbox -------------------------------------------------------------------
  // Only an acknowledged POST gets a held bubble. Restored deliveries stay
  // in the composer until the user chooses to send or discard each one.
  var outbox = [], outboxPosting = false, outboxRows = null, recoveredRows = null, deliverySequence = 0, OUTBOX_LINGER = 30000, OUTBOX_WAIT = 30000, OUTBOX_ROUTER_WAIT = 305000;
  function outboxUnsent() { return outbox.some(function (m) { return !m.acked; }); }
  function outboxInFlight() { return outbox.some(function (m) { return !m.acked && !m.paused; }); }
  // A batch (sends the session read in one turn) carries its key on its
  // .user-batch wrapper; the bubbles inside it carry none.
  function lastUserEntry() {
    var us = q("#r-entries .msg.user[data-entry], #r-entries .user-batch[data-entry]");
    return us.length ? us[us.length - 1].getAttribute("data-entry") : "";
  }
  // heldAct is a copy of the server held bubble's steer or cancel button
  // (kind) for id, cloned from the composer's heldacts template; none on a
  // page without one.
  function heldAct(kind, id) {
    var tpl = doc.querySelector("#heldacts"), b = tpl && tpl.content.querySelector("[data-" + kind + "]");
    if (!b) return null;
    b = b.cloneNode(true);
    b.setAttribute("data-" + kind, id);
    return b;
  }
  function ucmdUnescapeXml(text) {
    var entities = { "&#91;": "[", "&lt;": "<", "&gt;": ">", "&quot;": '"', "&apos;": "'", "&#39;": "'", "&amp;": "&" };
    return String(text || "").replace(/&#91;|&lt;|&gt;|&quot;|&apos;|&#39;|&amp;/g, function (s) { return entities[s]; });
  }
  // parseUcmdAddBlock mirrors wsinbox.parseUserCommandAdd: the request text of
  // a <ws:ucmd-add> block (the agent-facing guidance is never shown).
  function parseUcmdAddBlock(norm) {
    var open = '<ws:ucmd-add scope="worktree" tool="session.register_user_command">';
    var firstNL = norm.indexOf("\n");
    if (firstNL < 0 || norm.slice(0, firstNL) !== open || norm.slice(-15) !== "\n</ws:ucmd-add>") return null;
    var body = norm.slice(firstNL + 1, -14).trim();
    if (body.indexOf("<request>") !== 0) return null;
    var end = body.indexOf("</request>");
    if (end < 0) return null;
    var req = body.slice(9, end), rest = body.slice(end + 10).trim();
    if (rest.indexOf("<attachments>") === 0) {
      var ae = rest.indexOf("</attachments>");
      if (ae < 0) return null;
      rest = rest.slice(ae + 14).trim();
    }
    if (rest.indexOf("<mcp-guidance>") !== 0 || rest.slice(-15) !== "</mcp-guidance>") return null;
    if (req.indexOf("<") >= 0 || !req.trim()) return null;
    return { add: true, request: ucmdUnescapeXml(req), label: "", cmd: "", cwd: "", prompt: "", edited: false };
  }
  function parseUcmdBlock(raw) {
    var norm = String(raw || "").replace(/\r\n/g, "\n");
    if (norm.indexOf("<ws:ucmd-add") === 0) return parseUcmdAddBlock(norm);
    if (norm.indexOf("<ws:ucmd") !== 0 || norm.slice(-11) !== "\n</ws:ucmd>") return null;
    var firstNL = norm.indexOf("\n");
    if (firstNL < 0 || norm.charAt(firstNL - 1) !== ">") return null;
    var attrStr = norm.slice(8, firstNL - 1), label = "", edited = false, seenLabel = false, seenEdited = false;
    while (attrStr) {
      if (attrStr.charAt(0) !== " ") return null;
      attrStr = attrStr.slice(1);
      var am = /^([a-z]+)="([^"<]*)"/.exec(attrStr);
      if (!am) return null;
      if (am[1] === "label") {
        if (seenLabel) return null;
        seenLabel = true;
        label = ucmdUnescapeXml(am[2]);
      } else if (am[1] === "edited") {
        if (seenEdited || am[2] !== "true") return null;
        seenEdited = true;
        edited = true;
      } else {
        return null;
      }
      attrStr = attrStr.slice(am[0].length);
    }
    var body = norm.slice(firstNL + 1, -11);
    var cmdIdx = body.indexOf("<cmd");
    if (cmdIdx < 0) return null;
    if (cmdIdx > 0) {
      var lead = body.slice(0, cmdIdx);
      if (lead.charAt(lead.length - 1) !== "\n" || lead.indexOf("<") >= 0) return null;
    }
    var rest = body.slice(cmdIdx), cm = /^<cmd(?: cwd="([^"<]*)")?>/.exec(rest);
    if (!cm) return null;
    var cwd = cm[1] ? ucmdUnescapeXml(cm[1]) : "";
    rest = rest.slice(cm[0].length);
    var cmdEnd = rest.indexOf("</cmd>");
    if (cmdEnd < 0 || rest.slice(0, cmdEnd).indexOf("<") >= 0) return null;
    var cmd = ucmdUnescapeXml(rest.slice(0, cmdEnd));
    if (!cmd.trim()) return null;
    var tail = rest.slice(cmdEnd + 6), prompt = "";
    if (tail) {
      if (tail.indexOf("\n<prompt>") !== 0 || tail.slice(-9) !== "</prompt>") return null;
      var pBody = tail.slice(9, -9);
      if (pBody.indexOf("<") >= 0) return null;
      prompt = ucmdUnescapeXml(pBody);
    }
    return { label: label, edited: edited, cwd: cwd, cmd: cmd, prompt: prompt };
  }
  function splitUcmdParts(text) {
    if (!text || text.indexOf("<ws:ucmd") < 0) return [{ text: text || "" }];
    var tags = [], depth = 0, pos = 0;
    while (pos < text.length) {
      var start = text.indexOf("<", pos);
      if (start < 0) break;
      var opaqueEnd = window.WsCapsules.skipAttachment(text, start);
      if (opaqueEnd > start) { pos = opaqueEnd; continue; }
      var body = text.slice(start);
      var term = body.indexOf("<!--") === 0 ? "-->" : body.indexOf("<![CDATA[") === 0 ? "]]>" : body.indexOf("<?") === 0 ? "?>" : "";
      if (!term && body.indexOf("<!") === 0) break;
      if (term) {
        var stop = body.indexOf(term);
        if (stop < 0) break;
        pos = start + stop + term.length; continue;
      }
      var candidate = /^<\/?ws:ucmd(?:-add)?(?:[^A-Za-z0-9_.:-]|$)/.test(body), quote = "", end = start + 1;
      for (; end < text.length; end++) {
        var ch = text.charAt(end);
        if (quote) { if (ch === quote) quote = ""; continue; }
        if (ch === '"' || ch === "'") quote = ch;
        else if (ch === ">" || ch === "<") break;
      }
      if (end === text.length || text.charAt(end) !== ">") {
        if (candidate) { tags.push([start, text.length]); break; }
        if (depth > 0) break;
        pos = start + 1; continue;
      }
      pos = end + 1;
      if (candidate) {
        tags.push([start, pos]);
        if (text.charAt(start + 1) !== "/") depth++;
        else if (depth > 0) depth--;
      }
    }
    var parts = [], last = 0;
    for (var i = 0; i < tags.length; i++) {
      var s = tags[i][0];
      if (text.charAt(s + 1) === "/") continue;
      if (s > last) parts.push({ text: text.slice(last, s) });
      var d = 1, e = text.length;
      for (i++; i < tags.length; i++) {
        d += text.charAt(tags[i][0] + 1) === "/" ? -1 : 1;
        if (!d) { e = tags[i][1]; break; }
      }
      var raw = text.slice(s, e);
      var cmd = (s === 0 || text.charAt(s - 1) === "\n") && (e === text.length || /^\r?\n/.test(text.slice(e))) ? parseUcmdBlock(raw) : null;
      if (cmd) parts.push({ text: raw, ucmd: cmd });
      else parts.push({ text: raw });
      last = e;
    }
    if (last < text.length) parts.push({ text: text.slice(last) });
    return parts;
  }
  function formatUcmdPreview(text) {
    if (!text || text.indexOf("<ws:ucmd") < 0) return text || "";
    var out = [];
    splitUcmdParts(text).forEach(function (p) {
      if (p.ucmd && p.ucmd.add) {
        out.push(p.ucmd.request.replace(/\s+/g, " ").trim());
      } else if (p.ucmd) {
        var cmdLine = p.ucmd.cmd.replace(/\s+/g, " ").trim();
        if (p.ucmd.label && cmdLine) out.push("[" + p.ucmd.label + "] " + cmdLine);
        else if (cmdLine) out.push(cmdLine);
        else if (p.ucmd.label) out.push("[" + p.ucmd.label + "]");
      } else if (p.text && p.text.trim()) {
        out.push(p.text.trim());
      }
    });
    return out.join(" ");
  }
  // outboxRow is an unanswered send's place in the composer: its text on
  // one line, or its image markers when it has no text, and its cancel.
  function outboxRow(m) {
    var el = doc.createElement("div"), spin = animationSpinBlocks(), text = doc.createElement("span"), cancel = heldAct("cancel", "");
    el.className = "d-outbox-row";
    text.className = "d-outbox-text";
    var rowSummary = typeof stripTextBlocks === "function" ? stripTextBlocks(m.back.text || "").text : (typeof stripTextRefs === "function" ? stripTextRefs(m.back.text || "").text : (m.back.text || ""));
    rowSummary = formatUcmdPreview(rowSummary);
    text.textContent = rowSummary || outboxAttachmentSummary(m);
    el.appendChild(spin);
    el.appendChild(text);
    if (cancel) {
      cancel.addEventListener("click", function () { outboxCancel(m); });
      el.appendChild(cancel);
    }
    return el;
  }
  function outboxShowRows() {
    var row = ctext.closest && ctext.closest(".crow");
    if (!outboxRows && row) {
      outboxRows = doc.createElement("div");
      outboxRows.className = "d-outbox";
      outboxRows.setAttribute("aria-busy", "true");
      row.parentNode.insertBefore(outboxRows, row);
    }
    if (!outboxRows) return;
    outbox.forEach(function (m) { if (!m.acked && !m.paused && !m.cancel && m.row.parentNode !== outboxRows) outboxRows.appendChild(m.row); });
    outboxRows.hidden = !outboxRows.firstChild;
  }
  function outboxUnrow(m) {
    if (m.row.parentNode) m.row.parentNode.removeChild(m.row);
    if (outboxRows) outboxRows.hidden = !outboxRows.firstChild;
  }
  function nextDeliveryID() {
    return Date.now().toString(36) + "-" + Math.random().toString(36).slice(2) + "-" + ++deliverySequence;
  }
  function outboxAdd(m) {
    m.recoveryID = nextDeliveryID();
    m.recoveryState = "queued";
    m.row = outboxRow(m);
    outbox.push(m);
    outboxShowRows();
    followConvo();
    if (outboxPosting) saveDraft();
    else outboxPump();
  }
  function restoreDeliveries(deliveries) {
    if (!ctext || !deliveries.length) return;
    deliveries.forEach(function (m) {
      m.pics = (m.pics || []).map(loadDraftImage);
      m.pics.forEach(function (p) { imgSeq = Math.max(imgSeq, p.n); });
      m.tfiles = (m.tfiles || []).map(loadDraftTextFile);
      m.tfiles.forEach(function (f) {
        if (f.binary) binSeq = Math.max(binSeq, f.n);
        else txtSeq = Math.max(txtSeq, f.n);
      });
      outbox.push({ id: m.entryID, recoveryID: m.id, recoveryState: m.state, body: m.body,
        pics: m.pics, tfiles: m.tfiles, back: m.back, own: [], user: lastUserEntry(), paused: true, recoveryRestored: true, row: outboxRow(m) });
    });
    showRecoveredDeliveries();
  }
  function showRecoveredDeliveries() {
    var paused = outbox.filter(function (m) { return m.paused && !m.skewCancelling; });
    if (!recoveredRows && !paused.length) return;
    if (!recoveredRows) {
      var row = ctext.closest(".crow");
      if (!row) return;
      recoveredRows = doc.createElement("div");
      recoveredRows.className = "d-outbox d-outbox-recovery";
      row.parentNode.insertBefore(recoveredRows, row);
    }
    recoveredRows.replaceChildren();
    recoveredRows.hidden = !paused.length;
    paused.forEach(function (m) {
      var row = doc.createElement("div"), title = doc.createElement("strong"), text = doc.createElement("span");
      row.className = "d-outbox-row";
      title.textContent = wsT(m.recoveryState === "queued" ? "js.delivery.unsent" : "js.delivery.unknown");
      text.className = "d-outbox-text";
      var recSummary = typeof stripTextBlocks === "function" ? stripTextBlocks(m.back.text || "").text : (typeof stripTextRefs === "function" ? stripTextRefs(m.back.text || "").text : (m.back.text || ""));
      recSummary = formatUcmdPreview(recSummary);
      text.textContent = recSummary || outboxAttachmentSummary(m) ||
        (m.back.chips || []).map(function (c) { return c.note || c.answer || c.id; }).join(" · ") ||
        (m.back.topics || []).map(function (n) { return n.note || n.topic; }).join(" · ");
      row.append(title, text);
      function action(label, click) {
        var button = doc.createElement("button");
        button.type = "button";
        button.textContent = wsT(label);
        button.addEventListener("click", click);
        row.appendChild(button);
      }
      action(m.recoveryState === "queued" ? "js.delivery.send" : "js.delivery.resend", async function () {
        if (!m.paused || outbox.indexOf(m) < 0) return;
        if (m.recoveryState !== "queued" && !await window.wsConfirm(wsT("js.delivery.confirm"), {
          accept: wsT("js.delivery.resend"), opener: doc.activeElement
        })) return;
        if (!m.paused || outbox.indexOf(m) < 0) return;
        // A retrying autosave may already have acquired this renderer's
        // proposed ID while the paused controls were open. Reuse it until
        // a POST actually started; a response with unknown outcome still
        // requires a new explicit claim.
        var acquiredUnsent = m.recoveryClaimed && !m.sent;
        m.paused = false;
        m.cancel = false;
        m.sent = false;
        if (m.recoveryState !== "queued" && !m.recoveryClaim && !acquiredUnsent) {
          m.recoveryClaim = m.recoveryID; m.recoveryID = nextDeliveryID();
        }
        m.user = lastUserEntry();
        showRecoveredDeliveries();
        outboxShowRows();
        outboxPump();
        ctext.focus();
      });
      action("js.delivery.discard", function () {
        if (!m.paused || outbox.indexOf(m) < 0) return;
        outboxDrop(m);
        showRecoveredDeliveries();
        saveDraft();
        ctext.focus();
      });
      recoveredRows.appendChild(row);
    });
  }
  function pauseDeliveries(m, state) {
    cancelComposerFlush();
    m.recoveryState = state;
    outbox.forEach(function (entry) {
      if (entry.acked) return;
      entry.paused = true;
      outboxUnrow(entry);
    });
    showRecoveredDeliveries();
    saveDraft();
  }
  function prepareDelivery(m, submit, fail) {
    var files = m.tfiles || [];
    if ((files.length || m.body.textFileRefs || m.body.fileRefs) && assetsSkewed) {
      fail(false, wsT(m.body.fileRefs || files.some(function (f) { return f.binary; }) ? "js.binfile.skew.reload" : "js.textfile.skew.reload"));
      return;
    }
    var uploads = m.pics.filter(function (p) { return !p.ref; });
    var pending = files.filter(function (f) { return !f.ref; });
    if (!uploads.length && !pending.length) { submit(m.body); return; }
    Promise.all([
      Promise.all(uploads.map(async function (p) {
        return { name: p.name, data: p.data === null ? await imageData(p.blob) : p.data, n: p.n };
      })),
      Promise.all(pending.map(async function (f) {
        return { name: f.name || "", data: await textFileBase64(f.blob), n: f.n };
      }))
    ]).then(function (res) {
      var patch = {};
      if (res[0].length) patch.images = res[0];
      res[1].forEach(function (file, i) {
        var key = pending[i].binary ? "files" : "textFiles";
        if (!patch[key]) patch[key] = [];
        patch[key].push(file);
      });
      submit(Object.assign({}, m.body, patch));
    }, function () { fail(false, wsT("js.send.reading")); });
  }
  function persistOutbox(done) { saveDraft().then(done); }
  function outboxPump() {
    if (outboxPosting || draftDetached) return;
    var m = outbox.find(function (x) { return !x.acked && !x.paused; });
    if (!m) { pumpComposerFlush(); return; }
    outboxPosting = true;
    var previous = m.recoveryState, settled = false, wait = null, postingOutbox = outbox;
    function current() { return !draftDetached && outbox === postingOutbox; }
    m.recoveryState = "posting";
    m.cancelPreparation = function () {
      settled = true;
      if (!current()) return;
      outboxPosting = false;
      outboxPump();
    };
    function settle(ok, res, unknown) {
      if (settled || !current()) return;
      settled = true;
      clearTimeout(wait);
      outboxPosting = false;
      if (unknown || !ok && previous !== "queued") {
        pauseDeliveries(m, "unknown");
        if (!unknown) noteWarn(wsT("js.send.fail", res));
        return;
      }
      if (!ok) { outboxFail(res); return; }
      if (!res || typeof res.id !== "string" || !/^[0-9]{8}T[0-9]{6}\.[0-9]{9}Z-[0-9a-f]{8}$/.test(res.id)) {
        pauseDeliveries(m, "unknown");
        return;
      }
      if (res.routed === true) {
        // The auxiliary slot owns this ID. There is no Lead inbox entry
        // to echo, promote, or cancel even if cancel raced the response.
        outboxUnrow(m);
        outboxDrop(m);
        releaseTopics(m);
        if (typeof composerFlush !== "undefined" && composerFlush && (typeof rid === "undefined" || composerFlush.rid === rid)) {
          composerFlush.routed = true;
          composerFlush.heldBefore = composerFlush.steerFallback;
        }
        saveDraft();
        outboxPump();
        return;
      }
      var files = m.tfiles || [], binary = files.filter(function (f) { return f.binary; }).length;
      var missing = binary > 0 && res.files !== binary;
      if (missing || files.length > binary && res.textFiles !== files.length - binary) {
        cancelSkewedFileEntry(m, res.id, missing);
        return;
      }
      outboxAcked(m, res.id, res.steered);
      outboxPump();
    }
    persistOutbox(function (saved) {
      if (settled || !current()) return;
      if (m.recoveryConflict) { loseClaim(); return; }
      if (!saved) {
        outboxPosting = false;
        pauseDeliveries(m, previous);
        noteWarn(wsT("js.delivery.savefailed"));
        return;
      }
      prepareDelivery(m, function (body) {
        if (settled || !current()) return;
        function submit() {
          if (settled || !current()) return;
          // A reload can become necessary during encoding or the claim check.
          if ((body.files || body.fileRefs || body.textFiles || body.textFileRefs) && assetsSkewed) {
            settle(false, wsT(body.files || body.fileRefs ? "js.binfile.skew.reload" : "js.textfile.skew.reload"));
            return;
          }
          m.sent = true;
          m.live = doc.querySelector("#r-convlive .clive");
          // Compute pre-router eligibility once before arming the watchdog so
          // the 305s cold-start window and X-WS-Router header share one verdict.
          var routerEligible = typeof preRouterEligible === "function" ? !!preRouterEligible(body) : false;
          var waitMs = routerEligible ? (typeof OUTBOX_ROUTER_WAIT === "number" ? OUTBOX_ROUTER_WAIT : 305000) : OUTBOX_WAIT;
          wait = setTimeout(function () { settle(false, wsT("js.post.unreachable"), true); }, waitMs);
          post("message", body, settle, true, routerEligible);
        }
        if (!m.recoveryClaimed && !(m.recoveryRestored && previous === "queued")) { submit(); return; }
        // Encoding uploads can yield. Recheck the acquired ID only
        // at final submission, even if the draft save used its no-op cache.
        verifyRecoveryClaim(m).then(function (owned) {
          if (settled || !current()) return;
          if (!owned) { m.recoveryConflict = true; loseClaim(); return; }
          submit();
        }, function () {
          if (settled || !current()) return;
          outboxPosting = false;
          pauseDeliveries(m, previous);
          noteWarn(wsT("js.delivery.savefailed"));
        });
      }, settle);
    });
    function loseClaim() {
      outboxUnrow(m);
      outboxDrop(m);
      releaseTopics(m);
      saveDraft();
      m.cancelPreparation();
    }
  }
  function outboxAcked(m, id, steered) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("composer", "outboxAcked") : null;
    try {
      m.acked = true;
      m.id = id;
      m.steered = steered === true;
      m.steerDeclined = !!(m.body && m.body.steer && steered === false);
      m.at = Date.now();
      if (typeof composerFlush !== "undefined" && composerFlush && (typeof rid === "undefined" || composerFlush.rid === rid)) {
        if (m.body && m.body.steer) {
          if (steered === false) composerFlush.steerDeclined = true;
          else if (m.steered) composerFlush.steerSent = true;
          else composerFlush.steerFallback = true;
        } else {
          composerFlush.steerFallback = true;
        }
      }
      outboxUnrow(m);
      if (m.body.command) outboxDrop(m);
      else {
        var live = doc.querySelector("#r-convlive .clive");
        // A replacement empty live region already reflects an authoritative
        // render; do not resurrect the held message after that render.
        var emptyRender = m.live && live && m.live !== live && !Array.prototype.some.call(live.children, function (el) { return el.classList.contains("held"); });
        if (lastUserEntry() !== m.user || emptyRender) outboxDrop(m);
        else {
          m.el = outboxBubble(m);
          m.lingerTimer = setTimeout(function () { outboxDrop(m); }, OUTBOX_LINGER);
        }
        if (typeof boardScheduleFlushViewed === "function") boardScheduleFlushViewed();
        else if (typeof requestAnimationFrame === "function") {
          if (!outboxAcked._flushRaf) {
            outboxAcked._flushRaf = requestAnimationFrame(function () {
              outboxAcked._flushRaf = 0;
              boardFlushViewed(false);
            });
          }
        } else {
          boardFlushViewed(false);
        }
      }
      // A fresh draft numbers its images from 1 again once nothing, sent or
      // not, could name a number.
      if (!outboxUnsent() && !imgs.length && !(typeof textRefs !== "undefined" && textRefs.length) && !textFiles.length && !binFiles.length && !ctext.value && !chipList().length && !topicNotes().length) {
        imgSeq = 0;
        txtSeq = binSeq = 0;
      }
      saveDraft();
      outboxSync();
      followConvo();
      if (m.cancel) cancelEntry(id, function () { m.cancel = false; outboxSync(); followConvo(); });
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function outboxDrop(m) {
    var i = outbox.indexOf(m);
    if (i < 0) return;
    outbox.splice(i, 1);
    clearTimeout(m.lingerTimer);
    if (m.el && m.el.parentNode) m.el.parentNode.removeChild(m.el);
    m.pics.forEach(function (p) { if (imgs.indexOf(p) < 0 && imgTrash[p.n] !== p) release(p); });
  }
  function outboxFail(res) {
    cancelComposerFlush();
    var saved = outboxReturn(outbox.filter(function (m) { return !m.acked && !m.paused; }));
    noteWarn(wsT("js.send.fail", res));
    if (res === "board-replaced") {
      // Preserve returned text; boardDraft strips stale IDs after reload.
      saved.then(function (ok) { if (ok && !draftDetached) window.location.reload(); });
    }
  }
  function releaseTopics(m) {
    m.own.forEach(function (k) { if (!outbox.some(function (o) { return o.own.indexOf(k) >= 0; })) delete boardOwn[k]; });
  }
  function cancelSkewedFileEntry(m, id, binary) {
    cancelComposerFlush();
    var originRid = typeof rid === "undefined" ? null : rid;
    var url = originRid === null ? "cancel" : "/s/" + originRid + "/cancel";
    m.id = id;
    m.skewCancelling = true;
    m.paused = true;
    m.recoveryState = "unknown";
    saveDraft();
    post(url, { id: id }, function (ok, res) {
      m.skewCancelling = false;
      if (outbox.indexOf(m) < 0) return;
      if (!ok) {
        outboxUnrow(m);
        showRecoveredDeliveries();
        saveDraft();
        noteWarn(wsT("js.cancel.fail", res));
        outboxPump();
        return;
      }
      outboxReturn([m]);
      if (!outbox.includes(m)) noteWarn(wsT(binary ? "js.binfile.skew.missing" : "js.textfile.skew.missing"));
      outboxPump();
    });
  }
  function outboxReturn(back) {
    var previous = imgs.length;
    var restored = restoreHeld(back.map(function (m) {
      m.pics.forEach(function (p) { if (imgs.indexOf(p) < 0) imgs.push(p); });
      // Keep provenance on the restore copy only. Even a text-only send
      // can quote a valid file tag for this session.
      var files = m.tfiles || [];
      return Object.assign({}, m.back, {
        fromOutbox: true,
        textFiles: files.filter(function (f) { return !f.binary; }),
        binFiles: files.filter(function (f) { return f.binary; })
      });
    }));
    if (restored === false) {
      imgs.length = previous;
      back.forEach(function (m) {
        m.paused = true;
        m.recoveryState = "queued";
        outboxUnrow(m);
      });
      showRecoveredDeliveries();
    } else {
      back.forEach(function (m) {
        var idx = outbox.indexOf(m);
        if (idx >= 0) outbox.splice(idx, 1);
        outboxUnrow(m);
        releaseTopics(m);
      });
    }
    return Promise.resolve(saveDraft());
  }
  function outboxCancel(m) {
    cancelComposerFlush();
    if (m.acked || m.cancel || outbox.indexOf(m) < 0) return;
    if (m.sent) { m.cancel = true; outboxUnrow(m); return; }
    outboxReturn([m]);
    if (m.cancelPreparation) m.cancelPreparation();
    if (!outbox.includes(m)) noteOk(wsT("js.cancel.ok"));
    ctext.focus();
  }
  function cancelEntry(id, failed) {
    var originRid = typeof rid === "undefined" ? null : rid;
    var originals = cancelOriginals(originRid);
    var epoch = typeof composerInputEpoch === "undefined" ? null : composerInputEpoch;
    post(originRid === null ? "cancel" : "/s/" + originRid + "/cancel", { id: id }, trackCancelResponse(function (ok, res) {
      if ((originRid !== null && originRid !== rid) || (epoch !== null && epoch !== composerInputEpoch) || cancelRestoreBooted === false) {
        if (ok) queueCancelRestore(originRid, id, res, originals);
        return;
      }
      if (!ok) { failed(); noteWarn(wsT("js.cancel.fail", res)); return; }
      if (hasWindowCapture(res)) {
        queueCancelRestore(originRid, id, res, originals);
        outbox.filter(function (m) { return m.acked && m.id === id; }).forEach(outboxDrop);
        return;
      }
      outbox.filter(function (m) { return m.acked && m.id === id; }).forEach(outboxDrop);
      if (restoreHeld([res]) === false) { queueCancelRestore(originRid, id, res, originals); return; }
      noteOk(wsT("js.cancel.ok"));
      ctext.focus();
    }));
  }
  function outboxAdoptSteered(oldID, newID) {
    outbox.filter(function (m) { return m.acked && m.id === oldID; }).forEach(function (m) {
      if (typeof newID !== "string" || !newID) { outboxDrop(m); return; }
      m.id = newID;
      if (m.el) {
        m.el.setAttribute("data-entry", newID);
        var cancel = m.el.querySelector("[data-cancel]");
        if (cancel) cancel.setAttribute("data-cancel", newID);
        var steer = m.el.querySelector("[data-steer]");
        if (steer) steer.parentNode.removeChild(steer);
      }
    });
    outboxSync();
  }
  function outboxSync() {
    var shown = outbox.filter(function (m) { return m.acked; });
    if (!shown.length) return;
    var c = doc.querySelector("#r-convlive .clive"), kids = c ? Array.prototype.slice.call(c.children) : [];
    var user = lastUserEntry(), now = Date.now();
    var held = function (m) {
      return m.id && kids.some(function (k) {
        return k !== m.el && k.classList.contains("held") &&
          (k.getAttribute("data-entry") === m.id || k.getAttribute("data-steered-from") === m.id);
      });
    };
    shown = shown.filter(function (m) {
      if (user === m.user && now - m.at <= OUTBOX_LINGER && !held(m)) return true;
      outboxDrop(m);
      return false;
    });
    if (!c) return;
    // A bubble whose cancel is out stays hidden (outboxAcked).
    shown = shown.filter(function (m) { return !m.cancel; });
    var at = kids.filter(function (k) { return k.classList.contains("sentdata"); })[0] || null;
    if (shown.some(function (m) { return m.el.parentNode !== c; })) shown.forEach(function (m) { c.insertBefore(m.el, at); });
  }
