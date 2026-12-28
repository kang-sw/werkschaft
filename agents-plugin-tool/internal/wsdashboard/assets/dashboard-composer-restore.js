// Composer restoration of held messages.
  // --- Explore handoff capsule ----------------------------------------------
  // "Follow up with Lead" leaves one compact capsule naming an Explore card.
  // A send carries the card id (router_card_id with direct_lead) plus a bounded
  // gist prefix as a fallback summary, never the anchor text: the daemon
  // expands the card for the Lead. The capsule
  // records its session, so a draft shown elsewhere never sends it.
  var HANDOFF_ANCHOR = "[handoff]";
  function validHandoffCardID(id) {
    return typeof id === "string" && id.length > 0 && id.length <= 256 &&
      (typeof TextEncoder === "undefined" || new TextEncoder().encode(id).length <= 256);
  }
  function handoffCardOf(r) {
    var h = r && r.payload && r.payload.handoff;
    return h && h.rid === rid && validHandoffCardID(h.id) ? h.id : "";
  }
  // The capsule keeps the card's localized gist, bound to its session like the
  // id. A send prefixes it to the text so an unknown or evicted card, or a
  // daemon ignoring router_card_id, still delivers a meaningful message. A
  // cancel returns that text, so the restored capsule carries no gist.
  function handoffGistOf(r) {
    var h = r && r.payload && r.payload.handoff;
    return h && h.rid === rid && typeof h.gist === "string" ? h.gist.trim() : "";
  }
  // handoffGistPrefix fits the gist into the bytes left under the send cap
  // after the user's own text (usedBytes); that text is never cut. The prefix
  // ends in a blank line when user text follows.
  function handoffGistPrefix(gist, userText, usedBytes) {
    var cap = typeof TEXTREF_MAX_BYTES === "number" ? TEXTREF_MAX_BYTES : 65536;
    var sep = userText ? "\n\n" : "";
    var room = cap - usedBytes - sep.length;
    var g = String(gist || "").trim();
    if (!g || room <= 0) return "";
    // One linear pass: encodeInto stops at the last whole code point that fits.
    var buf = new Uint8Array(Math.min(room, g.length * 3));
    g = g.slice(0, new TextEncoder().encodeInto(g, buf).read).trim();
    return g ? g + sep : "";
  }
  // handoffUsedBytes is what the send already spends before the gist: the
  // planner's successful total (prose, kept blocks, mentions, closes and the
  // reserve of every file block, promoted textrefs included) plus the leading
  // whitespace its trim() excludes but the gist-prefixed text still carries.
  // Without a planner it measures the final text alone.
  function handoffUsedBytes(t, said, closing, plannedBytes) {
    var text = String(t || "");
    if (typeof plannedBytes === "number" && plannedBytes >= 0) {
      return plannedBytes + new TextEncoder().encode(text.slice(0, text.length - text.replace(/^\s+/, "").length)).length;
    }
    return typeof checkTextRefCap === "function" ? checkTextRefCap(text, said, closing).bytes : new TextEncoder().encode(text).length;
  }
  // Positional, last first: merged restores may repeat a generated key.
  function dropHandoffRows(rows) {
    rows.slice().sort(function (a, b) { return b.start - a.start; }).forEach(function (r) {
      ctext.setRangeText("", r.start, r.end + (ctext.value.charAt(r.end) === " " ? 1 : 0));
    });
  }
  // putHandoffCapsule follows the shared insertion rule (live caret, else
  // saved caret, else end). A newer handoff replaces the previous one.
  function putHandoffCapsule(ref, options) {
    var edit = inlineEditor();
    if (!edit || !ref || !validHandoffCardID(ref.id)) return null;
    dropHandoffRows(inlineRows("handoff"));
    var label = typeof ref.label === "string" && ref.label ? ref.label : wsT("js.router.handoff");
    var payload = { label: label, anchor: HANDOFF_ANCHOR, plain: label, handoff: { id: ref.id, rid: rid } };
    if (typeof ref.gist === "string" && ref.gist.trim()) payload.handoff.gist = ref.gist;
    if (typeof ref.title === "string" && ref.title) payload.title = ref.title;
    return edit.insertCapsule("handoff", payload, options);
  }
  // A cancelled handoff comes back as its user text plus router_card_id. The
  // draft's own handoff, being newer, wins; otherwise the newest restored
  // card returns ahead of the restored text.
  function restoreHandoff(list) {
    var edit = inlineEditor();
    if (!edit) return;
    var rows = inlineRows("handoff");
    dropHandoffRows(rows.slice(0, -1));
    if (rows.length) return;
    var newest = null;
    list.forEach(function (res) {
      if (res && !res.command && validHandoffCardID(res.router_card_id) && (!newest || (+res.sentAt || 0) >= (+newest.sentAt || 0))) newest = res;
    });
    if (newest) putHandoffCapsule({ id: newest.router_card_id }, { at: 0, preserveCaret: true });
  }
  // validMentions keeps the well-formed mentions of a list a cancel or a
  // stored draft returned.
  function validMentions(list) {
    return (Array.isArray(list) ? list : []).filter(function (m) {
      return m && typeof m.topic === "string" && m.topic && typeof m.text === "string" && m.text &&
        (!m.id || /^[0-9]{1,6}$/.test(String(m.id))) &&
        (m.entry == null || m.entry === "" || typeof m.entry === "string" && /^e[1-9][0-9]*$/.test(m.entry));
    }).map(function (m) {
      var out = m.id ? { topic: m.topic, id: String(m.id), text: m.text } : { topic: m.topic, text: m.text };
      if (m.entry) out.entry = m.entry;
      return out;
    });
  }
  // returnedStagedActions keeps a returned message's actions only for the board
  // they were staged on. A local copy names that board once. The daemon names
  // it on each action and leaves out an empty token.
  function returnedStagedActions(res) {
    return validStagedActions((Array.isArray(res.stagedActions) ? res.stagedActions : []).filter(function (a) {
      return a && (typeof res.boardIncarnation === "string" ? res.boardIncarnation : a.incarnation || "") === boardIncarnation;
    }));
  }
  // restoreHeld puts held messages a cancel or an interrupt took back into
  // the composer, in the order given (an interrupt's queue order: steered
  // first, then the rest, oldest first), ahead of the draft: their texts joined as
  // paragraphs, their answer chips, their mentions and web picks, their topic notes back
  // on the board's topics (restoreTopics), and their images as chips that
  // reference the written files, with their markers in the returned text
  // and notes. Each message's numbers move above the highest the draft and
  // the messages before it use, the markers in its text, chip notes, and
  // topic notes with them, so the restored draft never names a number
  // twice. An image no
  // restored text names (a message held before images were numbered, or a
  // note a newer one replaced) gets a marker in the composer, so the next
  // edit does not drop it.
  //
  // A returned command becomes the composer's selection (see the slash
  // commands section). Only one fits: a second, or one returned while
  // another is selected, comes back as its typed line, with a warning.
  function restoreHeld(list, unsavedMemory) {
    if (list.some(hasWindowCapture)) {
      list = restoreWindowCaptureHeld(list, unsavedMemory);
      if (!list) return false;
    }
    holdSync = true;
    restoringInlineBack = true;
    var restored;
    try { restored = restoreHeldNow(list); } finally { restoringInlineBack = false; holdSync = false; }
    if (restored === false) {
      if (list.some(hasWindowCapture)) draftUnsaved = true;
      // An interrupt has already removed these entries from the daemon.
      // Journal them once. Journal replays pass an explicit memory flag.
      if (unsavedMemory === undefined && list.length && list.every(function (res) { return res.id && !res.fromOutbox; })) {
        queueCancelRestoreList(rid, list.map(function (res) { return { id: res.id, payload: res }; }));
      }
      return false;
    }
    if (inlineEditor()) {
      // Held returns rehydrate as a block: blurred answers and every bundle append
      // at the end, unlike live board clicks that follow the saved caret.
      var restoreFocused = doc.activeElement === ctext || doc.activeElement === inlineEditor().editor;
      chipOrder.forEach(function (id) { if (!inlineRows("answer").some(function (r) { return r.key === id; })) putChip(chips[id], undefined, restoreFocused ? undefined : ctext.value.length); });
      syncInlineTopics();
      bselections.forEach(function (s) { if (!inlineRows("mention").some(function (r) { return r.key === s.key; })) putSelectionCapsule(s, false, false, ctext.value.length); });
      bmentions.forEach(function (m) { inlineEditor().insertCapsule("mention", { label: "[" + m.topic + "] " + m.text.replace(/\s+/g, " ").slice(0, 38), anchor: "[mention:" + m.topic + "]", plain: "[" + m.topic + "] " + m.text, mention: m }); });
      bmentions = [];
      wpicks.forEach(function (p) { inlineEditor().insertCapsule("pick", { label: p.selector, anchor: "[pick:" + p.selector + "]", plain: p.selector + " " + (p.text || ""), pick: p }); });
      wpicks = [];
      wconsoles.forEach(function (c) { inlineEditor().insertCapsule("console", { label: "console ×" + c.lines.length, anchor: "[console:" + c.url + "]", plain: "console ×" + c.lines.length + " " + c.url, console: c }); });
      wconsoles = [];
      restoreHandoff(list);
    }
    syncMarkers();
    renderImgs();
    return true;
  }
  function restoreHeldNow(list) {
    var cmd = null, astext = 0;
    list = list.map(function (res) {
      if (typeof boardIncarnation === "string" && +res.sentAt < Date.parse(boardIncarnation)) {
        // A cancelled pre-load send must not reattach its reused IDs.
        res = Object.assign({}, res, { chips: [], topics: [], mentions: [], closeRequests: [], stagedActions: [] });
        noteWarn(wsT("js.send.fail", "board-replaced"));
      }
      if (res.stagedActions && res.stagedActions.length && !returnedStagedActions(res).length) noteWarn(wsT("js.send.fail", "board-replaced"));
      var c = res.command;
      if (!c || !c.name) return res;
      if (!cmdSel && !cmd) { cmd = c; return {}; }
      astext++;
      return { text: "/" + c.name + (c.args ? " " + c.args : ""), fromOutbox: res.fromOutbox };
    });
    var files = planHeldFiles(list);
    if (!files) return false;
    var cur = ctext.value.trim(), top = imgSeq, backs = [], backOffset = 0, back, restoredSelections = [], backRanges = [];
    // The draft's mentions move with it, past its leading whitespace's trim.
    var lead = ctext.value.length - ctext.value.replace(/^\s+/, "").length;
    // Prepending and trimming are two edits; the generic single-splice matcher
    // cannot retain a trailing capture through both. Carry its exact range.
    var currentCaptures = inlineRows("capture").filter(function (r) {
      return r.start >= lead && r.end <= lead + cur.length;
    }).map(function (r) { return Object.assign({}, r, { start: r.start - lead, end: r.end - lead }); });
    Object.keys(allNums()).forEach(function (k) { top = Math.max(top, +k); });
    imgs.forEach(function (p) { top = Math.max(top, p.n); });
    // The newest send's answer wins (its sentAt; a later message on a tie),
    // whatever the list's queue order, and a chip attached since keeps its
    // newer answer.
    var got = {}, gotAt = {}, order = [];
    list.forEach(function (res, index) {
      var at = +res.sentAt || 0;
      var names = res.images || [], nums = res.nums || [], renum = {}, offset = top;
      var captureSlots = returnedWindowCaptureSlots(res).reduce(function (all, block) { return all.concat(block.imageSlots); }, []);
      names.forEach(function (name, i) {
        var n = nums[i] || i + 1, have = imgs.filter(function (p) { return p.ref === name.replace(/#p[0-9]+$/, "") || p.id === "ref:" + name; })[0];
        renum[n] = have ? have.n : n + offset;
        // A protected journal may supply durable bytes, correlated to this
        // response's original slot, name and number. Never borrow another image.
        var materialized = captureSlots.indexOf(i) >= 0 && Array.isArray(res.windowCaptureImages) && res.windowCaptureImages.find(function (p) {
          return p && p.slot === i && p.ref === name && p.n === n && p.blob instanceof Blob &&
            p.blob.type === "image/png" && p.blob.size > 0 && p.blob.size <= 10 * 1024 * 1024;
        });
        if (have && materialized && !have.blob) {
          have.url = URL.createObjectURL(materialized.blob);
          have.id = have.id || "ref:" + name;
          have.ref = ""; have.blob = materialized.blob; have.data = null;
        }
        if (!have) imgs.push(materialized ? { id: "ref:" + name, name: name, url: URL.createObjectURL(materialized.blob), data: null, ref: "", blob: materialized.blob, n: renum[n] }
          : { name: name, url: attachSrc(name), data: null, ref: name, n: renum[n] });
        top = Math.max(top, renum[n]);
      });
      var row = files[index];
      var markers = new RegExp(MARKER + "|" + TEXT_MARKER + "|" + BIN_MARKER, "g");
      function rn(s) {
        return window.WsCapsules.replaceAttachmentMarkers(s || "", markers, function (m, image, text, bin) {
          if (image && renum[image]) return marker(renum[image]);
          if (text && row.textNums[text]) return textMarker(row.textNums[text]);
          if (bin && row.binNums[bin]) return binMarker(row.binNums[bin]);
          return m;
        });
      }
      var originalInline = res.inline && inlineEditor();
      var split = splitSelectionText(originalInline ? res.inline.text : row.blocks.text), text = "", rr = [], pos = 0;
      var sourceRanges = originalInline ? selectionRanges(res.inline.capsules || [], split.cuts || []) : [];
      if (!originalInline && inlineEditor()) {
        sourceRanges = returnedCaptureSlots(Object.assign({}, res, { text: split.text })).map(function (block) {
          var key = "returned-capture-" + (res.windowCaptureCancelID ? res.windowCaptureCancelID + "-" + block.start : crypto.randomUUID());
          var c = block.capture, windowCard = c.card === "window", name = windowCard ? "" : c.path.split(/[\\/]/).pop();
          return { start: block.start, end: block.end, kind: "capture", id: key, key: key,
            label: windowCard ? wsT("js.camera.note.title") : name + " · " + c.rect.width + "×" + c.rect.height,
            payload: { anchor: "[capture:" + (windowCard ? "window" : c.path) + "]", capture: c } };
        });
      }
      var prefixOffset = backOffset + (backs.length ? 2 : 0);
      // Renumber gaps independently. A single-splice range matcher loses
      // multiple capsules when surrounding markers change digit width.
      sourceRanges.forEach(function (r) {
        text += rn(split.text.slice(pos, r.start));
        var anchor = r.kind === "capture" ? r.payload.anchor : rn(split.text.slice(r.start, r.end));
        var payload = r.payload && Object.assign({}, r.payload, { anchor: anchor });
        if (r.kind === "capture" && payload && payload.capture) {
          var c = payload.capture;
          payload.capture = Object.assign({}, c, { image: renum[c.image] || c.image });
        }
        rr.push(Object.assign({}, r, { start: prefixOffset + text.length, end: prefixOffset + text.length + anchor.length, payload: payload }));
        text += anchor;
        pos = r.end;
      });
      text += rn(split.text.slice(pos));
      backRanges = backRanges.concat(rr);
      if (originalInline) (res.inline.selections || []).forEach(function (s) { restoredSelections.push(s); });
      split.groups.forEach(function (s) { s.images = s.images.map(function (n) { return renum[n] || n; }); restoredSelections.push(s); });
      (res.chips || []).forEach(function (c) {
        var o = {};
        Object.keys(c).forEach(function (k) { o[k] = c[k]; });
        if (c.note) o.note = rn(c.note);
        if (!got[c.id]) order.push(c.id);
        else if (at < gotAt[c.id]) return;
        got[c.id] = o;
        gotAt[c.id] = at;
      });
      var topicRestore = Array.isArray(res.noteEntries) && res.noteEntries.length
        ? res.noteEntries.map(function (tn) { return { key: tn.key, kind: tn.kind, topic: tn.topic, boardTopic: tn.boardTopic, id: tn.id, note: rn(tn.note), voiceInput: !!tn.voiceInput }; })
        : (res.topics || []).map(function (tn) { return { topic: tn.topic, note: rn(tn.note) }; });
      var stray = restoreTopics(topicRestore);
      if (stray.length) text += (text ? "\n\n" : "") + stray.join("\n");
      if (text) { backOffset += (backs.length ? 2 : 0) + text.length; backs.push(text); }
    });
    imgSeq = top;
    order.forEach(function (id) { if (!chips[id]) { putChip(got[id]); setItem(id, got[id]); } });
    back = backs.join("\n\n");
    bselections = restoredSelections.concat(bselections);
    var named = allNums(), inBack = markerNums(back), missing = [];
    backRanges.forEach(function (r) {
      var c = r.kind === "capture" && r.payload && r.payload.capture;
      if (c && Number.isSafeInteger(c.image) && c.image > 0) inBack[c.image] = true;
    });
    imgs.forEach(function (p) { if (!named[p.n] && !inBack[p.n]) missing.push(marker(p.n)); });
    var namedTxt = attachmentMarkerNums(ctext.value, TEXT_MARKER), inBackTxt = attachmentMarkerNums(back, TEXT_MARKER);
    textRefs.concat(textFiles).forEach(function (f) {
      if (!namedTxt[f.n] && !inBackTxt[f.n]) missing.push(textMarker(f.n));
    });
    var namedBin = allBinNums(), inBackBin = binMarkerNums(back);
    binFiles.forEach(function (f) {
      if (!namedBin[f.n] && !inBackBin[f.n]) missing.push(binMarker(f.n));
    });
    if (missing.length) back += (back ? "\n" : "") + missing.join(" ");
    ctext.value = back + (back && cur ? "\n\n" : "") + cur;
    if (inlineEditor() && (backRanges.length || currentCaptures.length)) {
      var prefixSize = back.length + (back && cur ? 2 : 0);
      var current = inlineEditor().snapshot().filter(function (r) { return r.kind !== "capture"; });
      current = current.concat(currentCaptures.map(function (r) {
        return Object.assign({}, r, { start: r.start + prefixSize, end: r.end + prefixSize });
      }));
      inlineEditor().restore(backRanges.concat(current).sort(function (a, b) { return a.start - b.start; }));
    }
    grow();
    if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue();
    shiftMentions(back.length + (back && cur ? 2 : 0) - lead);
    imgs.sort(function (a, b) { return a.n - b.n; });
    textRefs.sort(function (a, b) { return a.n - b.n; });
    textFiles.sort(function (a, b) { return a.n - b.n; });
    binFiles.sort(function (a, b) { return a.n - b.n; });
    // Their mentions go back ahead of the draft's, in the order given.
    var held = [];
    list.forEach(function (res) { if (!res.inline) held = held.concat(validMentions(res.mentions)); });
    bmentions = held.concat(bmentions);
    var requests = [];
    list.slice().sort(function (a, b) { return (+a.sentAt || 0) - (+b.sentAt || 0); }).forEach(function (res) { requests = requests.concat(validCloseRequests(res.closeRequests)); });
    requests = validCloseRequests(requests);
    // Keep current capsules intact: an in-flight send compares their identity.
    closeRequests.forEach(function (r) {
      var i = requests.findIndex(function (v) { return v.topic === r.topic; });
      if (i < 0) requests.push(r); else requests[i] = r;
    });
    closeRequests = requests;
    // The newest send's decision for a topic wins, and the draft's own is newer still.
    var actions = [];
    list.slice().sort(function (a, b) { return (+a.sentAt || 0) - (+b.sentAt || 0); }).forEach(function (res) { actions = actions.concat(returnedStagedActions(res)); });
    if (actions.length) stagedActions = validStagedActions(actions.concat(stagedActions));
    // So do their picked elements and console blocks.
    var hp = [], hc = [];
    list.forEach(function (res) { if (!res.inline) { hp = hp.concat(validPicks(res.picks)); hc = hc.concat(validConsoles(res.consoles)); } });
    wpicks = hp.concat(wpicks);
    wconsoles = hc.concat(wconsoles);
    // Any restored voice-dictated message marks the merged draft; a restored
    // command (never voice-marked) leaves no marker behind.
    if (cmd) composerVoiceInput = voiceInputDismissed = voiceInput = false;
    else if (list.some(function (res) { return !!res.voiceInput; })) { composerVoiceInput = true; voiceInputDismissed = false; }
    if (!cmd) recomputeVoiceInput({ skipRender: true, skipDraft: true });
    renderChips();
    if (cmd) {
      if (ctext.value.trim()) setCommand(cmd.name, cmd.args || "");
      else if (ctext.wsc) restoreInlineCommand(cmd);
      else { ctext.value = cmd.args || ""; grow(); clearMentions(); setCommand(cmd.name); if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue(); }
    }
    if (astext) noteWarn(wsT("js.cmd.astext"));
  }
  // Restore returned topic notes after the text already held in the store.
  // A topic no longer on the board comes back as a "[topic] note" line in
  // the composer text so its note is not lost.
  function restoreTopics(list) {
    var stray = [];
    list.forEach(function (tn) {
      var meta = tn && tn.key ? (parseTypedNoteKey(tn.key) || boardNoteMeta(tn)) : boardNoteMeta(tn && tn.topic);
      var key = meta.key;
      var boardTopic = meta.topic || tn.boardTopic || tn.topic.replace(/#p[0-9]+$/, "");
      var topic = boardQ("section.topic[data-topic]").filter(function (el) { return el.getAttribute("data-topic") === boardTopic; })[0];
      var n = window.WsBoardNotes.get(key), note = (tn.note || "").trim();
      if (!note) return;
      if (!topic) { stray.push("[" + (tn.topic || meta.wireTopic || boardTopic) + "] " + note); return; }
      var cur = n ? n.text.trim() : "";
      if (cur === note || cur.indexOf(note) >= 0) return;
      window.WsBoardNotes.set(key, { note: cur ? cur + "\n" + note : note, voiceInput: !!(tn.voiceInput || n && n.voiceInput) });
      syncBoardNote(topic, { key: key, topic: boardTopic });
    });
    return stray;
  }
  // restoreInlineCommand writes a returned command into the empty box as a
  // fresh pick leaves it: the skill capsule at offset zero, one space, then
  // its arguments, with the caret at the end.
  function restoreInlineCommand(cmd) {
    var v = cmd.name + " " + (cmd.args || "");
    ctext.value = v;
    ctext.wsc.restore([{ start: 0, end: cmd.name.length, kind: "skill", id: cmd.name, label: cmd.name }]);
    ctext.setSelectionRange(v.length, v.length);
    grow(); clearMentions();
    if (typeof syncAutoMultilineFromValue === "function") syncAutoMultilineFromValue();
  }
  function cancelHeld(btn) {
    btn.disabled = true;
    cancelEntry(btn.getAttribute("data-cancel"), function () { btn.disabled = false; });
  }
