// Composer chips and inline answer state.
  // --- composer: never inside a region, so a swap never touches it ---------
  // With a live host adapter the composer sends: the typed text plus one
  // answer chip per board item. Clicking an option, ok/no, or an
  // acknowledgement on a card attaches (or replaces) that item's chip; the
  // chips live here, so a chip outlives its card leaving the board.
  var ctext = $("ctext"), cchips = $("cchips"), rsbadges = $("rsbadges");
  if (ctext && window.WsCapsules && !(typeof hideComposer !== "undefined" && hideComposer)) window.WsCapsules.attach(ctext);
  var chips = {}, chipOrder = [];
  // bmentions are the board mentions the composer holds, in the order added
  // (board mentions, below).
  var bmentions = [];
  // New pushes retain their source, one memo, and image references together.
  // Drafts and requests serialize these views into the existing text field.
  var bselections = [];
  // Board actions belong to this composer's frozen board incarnation. The
  // empty string is a valid never-loaded board. A missing token is not.
  var stagedActions = [], stagedCaps = new Map(), heldStamps = new Map(), stampRegistered = false;
  function stampTopicTitle(topic, fallback) {
    var section = $(wbTopicTarget(topic));
    var label = section && section.querySelector(":scope > .tophead > .tbar .tname");
    return label && label.textContent.trim() || fallback || topic;
  }
  function validStagedActions(list) {
    if (!Array.isArray(list) || typeof boardIncarnation !== "string") return [];
    var byTopic = new Map();
    list.forEach(function (a) {
      if (!a || a.kind !== "topic_rubber_stamp" || typeof a.on !== "boolean" || typeof a.topic !== "string") return;
      if (a.incarnation !== undefined && a.incarnation !== boardIncarnation) return;
      var topic = a.topic.trim();
      if (!topic || /[\u0000-\u001f\u007f-\u009f]/.test(a.topic) || new TextEncoder().encode(topic).length > 200) return;
      var title = stampTopicTitle(topic, typeof a.title === "string" && a.title.trim());
      byTopic.set(topic, { kind: a.kind, topic: topic, on: a.on, title: title });
    });
    return Array.from(byTopic.values());
  }
  function stagedActionChip(action, editable) {
    var cap = doc.createElement("span"), badge = doc.createElement("span"), title = doc.createElement("span");
    cap.className = "rs-cap " + (action.on ? "is-enable" : "is-disable");
    cap.setAttribute("data-stamp-topic", action.topic);
    cap.setAttribute("data-stamp-on", String(action.on));
    badge.className = "rs-cap-badge";
    var icon = gIcon(action.on ? "stamp-spark" : "stamp-unplug");
    icon.setAttribute("viewBox", "0 0 26 16");
    badge.appendChild(icon);
    var state = action.on ? wsT("js.wb.stamp.on") : wsT("js.wb.stamp.off");
    badge.appendChild(doc.createTextNode(state));
    if (editable) badge.title = state;
    cap.appendChild(badge);
    title.className = "rs-cap-topic";
    title.textContent = title.title = action.title || action.topic;
    cap.appendChild(title);
    if (editable) {
      var remove = doc.createElement("button");
      remove.type = "button";
      remove.className = "unchip";
      remove.setAttribute("data-remove-action", action.topic);
      remove.title = wsT("js.wb.stamp.unstage");
      remove.setAttribute("aria-label", remove.title + " · " + title.title);
      remove.appendChild(gIcon("x"));
      cap.appendChild(remove);
    } else cap.setAttribute("data-stamp-incarnation", boardIncarnation);
    return cap;
  }
  function updateStagedTitle(cap, label) {
    var title = cap.querySelector(".rs-cap-topic");
    if (title.title === label) return;
    title.textContent = title.title = label;
    var remove = cap.querySelector("[data-remove-action]");
    remove.setAttribute("aria-label", remove.title + " · " + label);
  }
  function renderStagedActions() {
    // Remove stale keys first so dismissing a neighbour never moves a focused button.
    var next = new Map();
    stagedActions.forEach(function (a) {
      var cap = stagedCaps.get(a.topic);
      if (!cap || cap.getAttribute("data-stamp-on") !== String(a.on)) cap = stagedActionChip(a, true);
      else updateStagedTitle(cap, a.title);
      next.set(a.topic, cap);
    });
    stagedCaps.forEach(function (cap, topic) {
      if (next.get(topic) !== cap) rsbadges.removeChild(cap);
    });
    var index = 0;
    next.forEach(function (cap) {
      var current = rsbadges.children[index++];
      if (!current) rsbadges.appendChild(cap);
      else if (current !== cap) rsbadges.insertBefore(cap, current);
    });
    stagedCaps = next;
    if (rsbadges.hidden !== !next.size) rsbadges.hidden = !next.size;
  }
  function stampComposerCurrent() {
    if (!stampRegistered || !rid || rid !== root.getAttribute("data-rid") || hideComposer ||
        !ctext.isConnected || !cchips.isConnected || !rsbadges.isConnected || typeof boardIncarnation !== "string" ||
        boardIncarnation !== root.getAttribute("data-board-incarnation")) return false;
    // JSON shell patches can replace the history marker without replacing the root.
    var board = region("board"), marker = board && board.querySelector("template[data-history-images]");
    return !marker || (marker.getAttribute("data-board-incarnation") || "") === boardIncarnation;
  }
  function syncStampButtons() {
    var enabled = stampComposerCurrent(), pending = new Map();
    if (enabled) {
      heldStamps.forEach(function (on, topic) { pending.set(topic, on ? "held-on" : "held-off"); });
      stagedActions.forEach(function (a) { pending.set(a.topic, a.on ? "staged-on" : "staged-off"); });
    }
    var repose = false;
    boardQ("section.topic[data-topic] button.wb-topic-rubber-stamp").forEach(function (button) {
      var section = button.closest("section.topic[data-topic]");
      var committed = button.getAttribute("data-stamp-committed") === "on";
      var hidden = section.classList.contains("closed") || (!enabled && !committed);
      var disabled = !enabled && committed;
      var pose = hidden ? null : pending.get(section.getAttribute("data-topic")) || null;
      if (button.getAttribute("data-stamp-pending") !== pose) {
        repose = true;
        if (pose) button.setAttribute("data-stamp-pending", pose);
        else button.removeAttribute("data-stamp-pending");
      }
      var label = pose ? (pose.startsWith("held") ? wsT("js.wb.stamp.held") : wsT("js.wb.stamp.unstage")) :
        disabled ? wsT("js.wb.stamp.active") : committed ? wsT("js.wb.stamp.disable") : wsT("js.wb.stamp.enable");
      if (button.disabled !== disabled) button.disabled = disabled;
      if (button.title !== label) button.title = label;
      if (button.getAttribute("aria-label") !== label) button.setAttribute("aria-label", label);
      if (button.hidden !== hidden) button.hidden = hidden;
    });
    // A staged or held pose changes with no board swap; Overview mirrors it.
    if (repose && window.WsOverview && window.WsOverview.refresh) window.WsOverview.refresh();
  }
  function removeStagedAction(topic) {
    stagedActions = stagedActions.filter(function (a) { return a.topic !== topic; });
    renderChips.staged();
    queueDraft();
  }
  function stageStamp(event) {
    var v = event.detail, button = event.target;
    if (!stampComposerCurrent() || !v || v.rid !== rid || v.incarnation !== boardIncarnation ||
        !inBoard(button) || !button.matches("button.wb-topic-rubber-stamp") || button.hidden) return;
    var section = button.closest("section.topic[data-topic]");
    if (!section || section.classList.contains("closed") || section.getAttribute("data-topic") !== v.topic ||
        v.on !== (button.getAttribute("data-stamp-committed") === "off")) return;
    if (stagedActions.some(function (a) { return a.topic === v.topic; })) { removeStagedAction(v.topic); return; }
    if (heldStamps.has(v.topic)) { stampNotice(wsT("js.wb.stamp.held")); return; }
    var action = validStagedActions([{ kind: "topic_rubber_stamp", topic: v.topic, title: v.title, on: v.on }])[0];
    if (!action) return;
    stagedActions = stagedActions.concat(action);
    renderChips.staged();
    queueDraft();
  }
  var stampNotices = new Set(), stampFailuresSeen = new Set();
  function stampNotice(message) {
    var notice = window.WsToast.show(message, { kind: "warn", onClose: function () { stampNotices.delete(notice); } });
    stampNotices.add(notice);
  }
  function readStampLive() {
    var live = region("convlive");
    if (!live || !stampRegistered || !rid || root.getAttribute("data-rid") !== rid) return false;
    var next = new Map(), failed = new Map();
    q("[data-stamp-failure]", live).forEach(function (row) {
      var id = row.getAttribute("data-stamp-failure");
      if (!id) return;
      var reason = row.getAttribute("data-stamp-reason");
      var message = row.hasAttribute("data-stamp-retry") ? wsT("js.wb.stamp.retry") :
        reason === "unconfirmed" ? wsT("js.wb.stamp.unconfirmed") :
        reason === "superseded" ? wsT("js.wb.stamp.superseded") : wsT("js.wb.stamp.failed");
      if (!failed.has(id)) failed.set(id, []);
      failed.get(id).push(stampTopicTitle(row.getAttribute("data-stamp-topic")) + " · " + message);
    });
    failed.forEach(function (messages, id) {
      var key = rid + "\n" + id;
      if (stampFailuresSeen.has(key)) return;
      stampFailuresSeen.add(key);
      if (stampFailuresSeen.size > 128) stampFailuresSeen.delete(stampFailuresSeen.values().next().value);
      stampNotice(messages.join("\n"));
    });
    q(".held .rs-cap", live).forEach(function (cap) {
      if (cap.getAttribute("data-stamp-incarnation") !== boardIncarnation || failed.has(cap.closest(".held").getAttribute("data-entry"))) return;
      var topic = cap.getAttribute("data-stamp-topic"), title = cap.querySelector(".rs-cap-topic");
      var label = stampTopicTitle(topic, title.textContent);
      if (title.textContent !== label) title.textContent = title.title = label;
      next.set(topic, cap.getAttribute("data-stamp-on") === "true");
    });
    // Streaming text also swaps convlive. Leave the board alone unless a
    // held decision actually appeared, changed or left.
    if (next.size === heldStamps.size && Array.from(next).every(function (pair) { return heldStamps.get(pair[0]) === pair[1]; })) return false;
    heldStamps = next;
    return true;
  }
  function syncStampLive() {
    if (readStampLive()) syncStampButtons();
  }
  function syncStampBoard() {
    // A board update can rename a staged topic or supply a previously missing title.
    if (stagedActions.length && stampComposerCurrent()) {
      var changed = false;
      stagedActions.forEach(function (a) {
        var label = stampTopicTitle(a.topic, a.title);
        if (label === a.title) return;
        a.title = label;
        updateStagedTitle(stagedCaps.get(a.topic), label);
        changed = true;
      });
      if (changed) queueDraft();
    }
    if (heldStamps.size) readStampLive();
    syncStampButtons();
  }
  function registerStampComposer() {
    if (stampRegistered || !rid || hideComposer || !ctext.isConnected || !cchips.isConnected) return;
    stampRegistered = true;
    sessionOn(doc, "wb-topic-rubber-stamp", stageStamp);
    sessionOn(doc, "wb-topic-rubber-stamp-sync", syncStampBoard);
    boardApplied.syncStamps = syncStampBoard;
    outboxSync.syncStamps = syncStampLive;
    var rendered;
    renderChips.staged = function () {
      if (rendered === stagedActions) return;
      renderStagedActions();
      rendered = stagedActions;
      syncStampButtons();
    };
    readStampLive();
    renderChips.staged();
    sessionScoped(function () {
      stampRegistered = false;
      boardApplied.syncStamps = outboxSync.syncStamps = renderChips.staged = null;
      stagedActions = [];
      stagedCaps.clear();
      rsbadges.textContent = "";
      rsbadges.hidden = true;
      heldStamps.clear();
      stampNotices.forEach(function (notice) { notice.close(); });
      syncStampButtons();
    });
  }
  if (ctext && cchips && rsbadges && $("composer") && !hideComposer) {
    onSessionBoot(registerStampComposer);
    registerStampComposer();
  }
  var closeRequests = [];
  function validCloseRequests(list) {
    var out = [];
    (Array.isArray(list) ? list : []).forEach(function (r) {
      if (!r || typeof r.topic !== "string" || !r.topic.trim() || /[\r\n\x00]/.test(r.topic) || typeof r.reason !== "string") return;
      var next = { topic: r.topic.trim(), reason: r.reason, voiceInput: !!r.voiceInput }, i = out.findIndex(function (v) { return v.topic === next.topic; });
      if (i < 0) out.push(next); else out[i] = next;
    });
    return out;
  }
  function focusCloseRequest(topic) {
    if (!cchips) return;
    var input = q("[data-close-reason]", cchips).filter(function (el) { return el.getAttribute("data-close-reason") === topic; })[0];
    if (input) input.focus();
  }
  function addCloseRequest(topic) {
    if (!ctext || !cchips || !topic) return;
    if (!closeRequests.some(function (r) { return r.topic === topic; })) {
      closeRequests.push({ topic: topic, reason: "" });
      renderChips();
      queueDraft();
    }
    focusCloseRequest(topic);
  }
  function removeCloseRequest(topic) {
    closeRequests = closeRequests.filter(function (r) { return r.topic !== topic; });
    recomputeVoiceInput({ skipRender: true, skipDraft: true });
    renderChips();
    queueDraft();
  }
  // Keep explicit composer provenance separate from the sources still staged
  // on the board. Dismissal suppresses their union until dictation commits.
  var composerVoiceInput = false, voiceInputDismissed = false, resettingVoiceInput = false;
  var voiceInput = false, voiceChipEl = null;
  function hasDerivedVoiceInput() {
    var store = window.WsBoardNotes;
    var popup = window.BoardPopupComposer && typeof window.BoardPopupComposer.shared === "function" && window.BoardPopupComposer.shared();
    var tr = window.WsTopicReply;
    return !!((store && typeof store.hasAnyVoiceInput === "function" && store.hasAnyVoiceInput()) ||
      (popup && typeof popup.isOpen === "function" && popup.isOpen() && typeof popup.getVoiceInput === "function" && popup.getVoiceInput()) ||
      (tr && typeof tr.isOpen === "function" && tr.isOpen() && typeof tr.getVoiceInput === "function" && tr.getVoiceInput()) ||
      bselections.some(function (s) { return !!s.voiceInput; }) ||
      closeRequests.some(function (r) { return !!r.voiceInput; }));
  }
  function recomputeVoiceInput(opts) {
    if (resettingVoiceInput) return;
    opts = opts || {};
    var next = !voiceInputDismissed && (composerVoiceInput || hasDerivedVoiceInput());
    if (next === voiceInput) return;
    voiceInput = next;
    if (!opts.skipRender) renderChips();
    if (!opts.skipDraft && !(typeof restoring !== "undefined" && restoring)) queueDraft();
  }
  function setVoiceInput(on) {
    composerVoiceInput = !!on;
    voiceInputDismissed = !on;
    recomputeVoiceInput();
  }
  function noteVoiceInputCommitted() {
    voiceInputDismissed = false;
    recomputeVoiceInput();
  }
  function getVoiceInput() { return !!voiceInput; }
  function clearVoiceInput() { setVoiceInput(false); }
  function makeVoiceChip(inline) {
    if (inline && voiceChipEl) return voiceChipEl;
    var vchip = doc.createElement("span"), vx = doc.createElement("button");
    vchip.className = inline ? "vox-input-chip wsc-voice-pin" : "vox-input-chip";
    if (inline) {
      vchip.setAttribute("contenteditable", "false");
      vchip.setAttribute("data-wsc-pin", "voice");
    }
    vchip.setAttribute("data-voice-input-chip", "1");
    vchip.appendChild(voiceBadge());
    vx.type = "button";
    vx.className = "vox-input-remove";
    vx.setAttribute("data-unvoice-input", "1");
    vx.title = wsT("js.voice.input.remove");
    vx.setAttribute("aria-label", vx.title);
    vx.textContent = "×";
    vchip.appendChild(vx);
    if (inline) voiceChipEl = vchip;
    return vchip;
  }
  function canInlineVoicePin(edit) { return !!(edit && typeof edit.setPin === "function"); }
  function syncVoicePin() {
    var edit = inlineEditor();
    if (!canInlineVoicePin(edit)) return false;
    edit.setPin(voiceInput ? makeVoiceChip(true) : null, clearVoiceInput);
    if (cchips) {
      var stray = cchips.querySelector && cchips.querySelector("[data-voice-input-chip]");
      if (stray && stray.parentNode) {
        stray.parentNode.removeChild(stray);
        cchips.hidden = !cchips.firstChild;
      }
    }
    return true;
  }
  window.WsComposer = Object.assign(window.WsComposer || {}, { setVoiceInput: setVoiceInput, getVoiceInput: getVoiceInput, hasDerivedVoiceInput: hasDerivedVoiceInput, recomputeVoiceInput: recomputeVoiceInput, noteVoiceInputCommitted: noteVoiceInputCommitted });
  if (window.WsBoardNotes && typeof window.WsBoardNotes.subscribe === "function") window.WsBoardNotes.subscribe(function () { recomputeVoiceInput(); });
  // voiceBadge is the red circular mic badge shared by the composer chip and
  // the optimistic held bubble; dashboard.tmpl renders the same markup.
  function voiceBadge() {
    var badge = doc.createElement("span"), label = wsT("js.voice.input.badge"), ns = "http://www.w3.org/2000/svg";
    var svg = doc.createElementNS ? doc.createElementNS(ns, "svg") : doc.createElement("svg");
    var use = doc.createElementNS ? doc.createElementNS(ns, "use") : doc.createElement("use");
    badge.className = "vox-badge";
    badge.setAttribute("role", "img");
    badge.setAttribute("aria-label", label);
    badge.setAttribute("title", label);
    svg.setAttribute("class", "i");
    svg.setAttribute("aria-hidden", "true");
    use.setAttribute("href", "#i-mic");
    svg.appendChild(use);
    badge.appendChild(svg);
    return badge;
  }
  // wpicks and wconsoles are the web card's picked elements and console
  // blocks the composer holds, in the order added (web picks, below).
  var wpicks = [], wconsoles = [];
  function inlineEditor() { return ctext && ctext.wsc && ctext.wsc.insertCapsule ? ctext.wsc : null; }
  function inlineRows(kind) { var edit = inlineEditor(); return edit ? edit.ordered().filter(function (r) { return r.kind === kind; }) : []; }
  function wbTopicTarget(name) {
    if (typeof window !== "undefined" && window.WsCapsules && window.WsCapsules.topicTarget) return window.WsCapsules.topicTarget(name);
    if (typeof name !== "string" || !name) return "";
    var bytes = typeof TextEncoder !== "undefined" ? new TextEncoder().encode(name) : [];
    var hex = "";
    for (var i = 0; i < bytes.length; i++) hex += ("0" + bytes[i].toString(16)).slice(-2);
    return hex ? "topic-" + hex : "";
  }
  // Chip objects retain their semantic snapshot; an explicit item refreshes
  // navigation after a move. Failed or implicit lookups must remain retryable.
  var chipNavigation = new WeakMap();
  function answerNav(c, itemEl) {
    if (!itemEl && c && chipNavigation.has(c)) return chipNavigation.get(c);
    var el = itemEl || (c && c.id && typeof boardItem === "function" ? boardItem(c.id) : null);
    var sec = el && typeof el.closest === "function" ? el.closest("section.topic[data-topic]") : null;
    var topicName = (c && c.topic) || (sec && sec.getAttribute("data-topic")) || "";
    var wbTopic = (sec && typeof sec.id === "string" && /^topic-(?:[0-9a-f]{2})+$/.test(sec.id) ? sec.id : "") || wbTopicTarget(topicName);
    var num = c && c.id ? parseInt(c.id, 10) : 0;
    var nav = (el && typeof el.id === "string" && /^(?:item|check)-[1-9][0-9]*$/.test(el.id) ? el.id : "") || (num > 0 ? "item-" + num : "");
    var result = wbTopic && nav ? { topic: wbTopic, nav: nav } : null;
    if (c && itemEl) {
      if (result) chipNavigation.set(c, result);
      else chipNavigation.delete(c);
    }
    return result;
  }
  function mentionNav(m) {
    if (!m || typeof m.topic !== "string" || !m.topic) return null;
    var topicID = wbTopicTarget(m.topic);
    if (!topicID) return null;
    var num = m.id ? Number(m.id) : 0;
    var nav = (m.entry && /^e[1-9][0-9]*$/.test(m.entry) ? m.entry : "") ||
      (num > 0 && num <= 999999 && Math.floor(num) === num ? "item-" + num : "") ||
      topicID;
    return { topic: topicID, nav: nav };
  }
  function applyChipNav(el, nav, asLink) {
    if (!el || !nav || !nav.topic || !nav.nav) return;
    if (asLink) { el.setAttribute("role", "link"); el.setAttribute("tabindex", "0"); }
    el.setAttribute("data-wb-topic", nav.topic);
    el.setAttribute("data-wb-nav", nav.nav);
  }
  function answerCapsule(c, itemEl) {
    var nav = answerNav(c, itemEl);
    var p = { label: "(" + c.id + ")=" + (c.answer || "note"), anchor: "(" + c.id + ")=" + (c.answer || "note"), plain: "(" + c.id + ")=" + (c.answer || "note") + (c.note ? " " + c.note : ""), answer: c };
    if (nav) { p.wbTopic = nav.topic; p.wbNav = nav.nav; }
    return p;
  }
  function topicNoteCapsuleKey(n) {
    if (n.kind === "panel") return n.key;
    if (n.boardTopic && (n.boardTopic.indexOf("panel:") === 0 || n.boardTopic.indexOf("topic:") === 0)) return n.key;
    return n.boardTopic || n.topic;
  }
  function capsuleNoteRef(r) {
    return (r && r.payload && r.payload.noteKey) || (r && r.key) || "";
  }
  function topicNoteCapsule(n) {
    var note = n.value.trim(), boardTopic = n.boardTopic || n.topic, topicID = wbTopicTarget(boardTopic);
    var p = {
      label: "[" + n.topic + "] " + note.replace(/\s+/g, " ").slice(0, 40),
      anchor: "[note:" + n.topic + "]",
      plain: "[" + n.topic + "] " + note,
      topic: n.topic,
      boardTopic: boardTopic,
      noteKey: n.key,
      noteKind: n.kind || "topic",
      note: note
    };
    if (n.kind === "panel" && n.id) p.panel = n.id;
    if (topicID) { p.wbTopic = topicID; p.wbNav = topicID; }
    return p;
  }
  var restoringInlineBack = false;
  function syncInlineTopics() {
    var edit = inlineEditor(); if (!edit) return;
    if (restoringInlineBack) return;
    var notes = topicNoteEntries();
    var was = syncingInline; syncingInline = true;
    try {
      inlineRows("topic-note").forEach(function (r) {
        if (!notes.some(function (n) { return topicNoteCapsuleKey(n) === r.key; })) edit.remove("topic-note", r.key);
      });
      notes.forEach(function (n) {
        var rkey = topicNoteCapsuleKey(n);
        var exists = inlineRows("topic-note").some(function (r) { return r.key === rkey; });
        if (!n.value.trim()) { if (exists) edit.remove("topic-note", rkey); return; }
        if (exists) edit.upsert("topic-note", rkey, topicNoteCapsule(n));
        else edit.insertCapsule("topic-note", topicNoteCapsule(n), { key: rkey, preserveCaret: true });
      });
    } finally { syncingInline = was; }
  }
  // The editor owns order and deletion. Board controls remain a view of its
  // answer and note tokens; this guard prevents a board change echoing back.
  var syncingInline = false;
  if (ctext) ctext.addEventListener("wsc:clipboard-blocked", function (e) {
    noteWarn(wsT(e.detail.action === "cut" ? "js.composer.capture.cut-blocked" : "js.composer.capture.paste-blocked"));
  });
  if (ctext) ctext.addEventListener("wsc:change", function (e) {
    if (syncingInline) return;
    syncingInline = true;
    try {
      (e.detail.removed || []).forEach(function (r) {
        if (r.kind === "capture" && !restoringInlineBack && r.payload && r.payload.capture) {
          var n = r.payload.capture.image, image = imgs.find(function (it) { return it.n === n; }) || imgTrash[n];
          if (image) unattach(image);
        }
        if (r.kind === "answer") { var remItem = setItem(r.key, null); dropChip(r.key, true, false, remItem); }
        if (r.kind === "topic-note") clearTopicNote(capsuleNoteRef(r));
        if (r.kind === "mention" && r.payload && r.payload.selectionKey) {
          var at = bselections.findIndex(function (s) { return s.key === r.payload.selectionKey; });
          if (at >= 0) dropSelection(at, true);
        }
      });
      (e.detail.added || []).forEach(function (r) {
        if (r.kind === "answer" && r.payload && r.payload.answer) {
          putChip(r.payload.answer);
          var addItem = setItem(r.key, r.payload.answer);
          if (typeof syncWbUpdateItems === "function") {
            var addHints = Object.create(null);
            addHints[r.key] = { openEl: addItem, staged: r.payload.answer, skipVirtual: true };
            syncWbUpdateItems([r.key], addHints);
          }
        }
        if (r.kind === "topic-note" && r.payload && r.payload.note) {
          if (window.WsBoardNotes) {
            var addKey = boardNoteKey(r.payload.noteKey ? { key: r.payload.noteKey, kind: r.payload.noteKind, boardTopic: r.payload.boardTopic, id: r.payload.panel } : capsuleNoteRef(r));
            var parsed = parseTypedNoteKey(addKey);
            var addTopic = r.payload.boardTopic || (parsed && parsed.topic) || r.key;
            window.WsBoardNotes.set(addKey, { note: r.payload.note });
            syncBoardNote(null, { key: addKey, topic: addTopic });
          }
        }
        if (r.kind === "mention" && r.payload && r.payload.selection && !bselections.some(function (s) { return s.key === r.key; })) {
          bselections.push(Object.assign({ key: r.key }, r.payload.selection));
        }
      });
    } finally { syncingInline = false; }
    queueDraft();
  });
  function chipList() { return inlineEditor() ? inlineRows("answer").map(function (r) { return r.payload && r.payload.answer; }).filter(Boolean) : chipOrder.map(function (id) { return chips[id]; }); }
  // A board click follows the saved caret; restore passes an explicit offset (at).
  function putChip(c, itemEl, at) {
    if (itemEl) answerNav(c, itemEl);
    if (!chips[c.id]) chipOrder.push(c.id);
    chips[c.id] = c;
    var edit = inlineEditor(); if (edit && !restoringInlineBack && !syncingInline) { var was = syncingInline; syncingInline = true; try {
      if (inlineRows("answer").some(function (r) { return r.key === c.id; })) edit.upsert("answer", c.id, answerCapsule(c, itemEl));
      else { var opts = { key: c.id, preserveCaret: true }; if (typeof at === "number") opts.at = at; edit.insertCapsule("answer", answerCapsule(c, itemEl), opts); }
    } finally { syncingInline = was; } }
  }
  function dropChip(id, fromEditor, skipWbSync, itemEl) {
    var had = Object.prototype.hasOwnProperty.call(chips, id);
    delete chips[id]; chipOrder = chipOrder.filter(function (x) { return x !== id; });
    var edit = inlineEditor(); if (edit && !fromEditor && !syncingInline) { var was = syncingInline; syncingInline = true; try { edit.remove("answer", id); } finally { syncingInline = was; } }
    if (!skipWbSync && had && typeof syncWbUpdateItems === "function") {
      var hints = Object.create(null);
      hints[id] = { openEl: itemEl || null, staged: null, skipVirtual: true };
      syncWbUpdateItems([id], hints);
    }
  }
  function boardItem(id) {
    return boardQ('.card[data-id="' + id + '"], .arow[data-id="' + id + '"], .ckrow[data-id="' + id + '"], .srow[data-id="' + id + '"]')[0] || null;
  }
  // readItem is a board item's answer as a chip; null when it has none.
  function readItem(item) {
    var pick = item.querySelector('.opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"]');
    var box = item.querySelector("label.ack > input, label.ck > input");
    var id = item.getAttribute("data-id"), note = window.WsBoardNotes && window.WsBoardNotes.get("item:" + id);
    var c = { id: id, answer: "", note: note ? note.text.trim() : "" };
    if (pick) c.answer = pick.getAttribute("data-opt") || pick.getAttribute("data-v");
    else if (item.hasAttribute("data-no")) c.answer = "no";
    else if (box && box.checked) c.answer = "ok";
    return c.answer || c.note ? c : null;
  }
  // setItem puts a chip's answer (or none) on the item's card and lets the
  // board's form script rebuild its reply line.
  function setItem(id, c) {
    var item = boardItem(id);
    if (window.WsBoardNotes) {
      if (c && c.note) window.WsBoardNotes.set("item:" + id, { note: c.note });
      else window.WsBoardNotes.delete("item:" + id);
    }
    if (!item) { syncBoardNote(null, { itemId: id }); return null; }
    q(".opt[data-opt], .btn[data-v]", item).forEach(function (b) {
      var v = b.getAttribute("data-opt") || b.getAttribute("data-v");
      b.setAttribute("aria-pressed", String(!!c && v === c.answer));
    });
    var box = item.querySelector("label.ack > input, label.ck > input");
    if (box) box.checked = !!c && c.answer === "ok";
    setCheckNo(item, !!c && c.answer === "no");
    syncBoardNote(item);
    return item;
  }
  // syncChips takes the answers of the items on the board into the chips.
  function syncChips(target) {
    if (!region("board") || !cchips) return;
    var items;
    if (target && typeof target.closest === "function") {
      var one = target.closest(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
      if (one) items = [one];
      else if (target.id === "ack-all") items = boardQ(".arow[data-id]");
      else if (target.closest("[data-tbar-ask]")) items = [];
      else if (target.closest("section.topic[data-topic]")) items = [];
      else items = boardQ(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
    } else {
      items = boardQ(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
    }
    var changedIds = [], hints = Object.create(null);
    items.forEach(function (item) {
      var c = readItem(item), id = item.getAttribute("data-id"), prev = chips[id];
      var changed = (!!c !== !!prev) || (c && prev && (c.answer !== prev.answer || c.note !== prev.note));
      if (c) putChip(c, item); else if (prev) dropChip(id, false, true, item);
      if (changed && id) {
        changedIds.push(id);
        hints[id] = { openEl: item, staged: c || null, skipVirtual: true };
      }
    });
    if (inlineEditor()) syncInlineTopics();
    if (!updateNoteChips()) renderChips();
    if (changedIds.length && typeof syncWbUpdateItems === "function") syncWbUpdateItems(changedIds, hints);
  }
  // Update note text in place to preserve focus and avoid rebuilding the strip.
  function updateNoteChips() {
    var edit = inlineEditor();
    if (syncVoicePin()) return true;
    // The fallback strip renders the voice badge when no inline editor is active.
    if (cchips && !!cchips.querySelector(".vox-input-chip") !== !!voiceInput) return false;
    if (edit) return true;
    var list = chipList(), notes = topicNoteEntries();
    var answers = q("[data-unchip]", cchips), topics = q("[data-tchip]", cchips);
    if (answers.length !== list.length || topics.length !== notes.length) return false;
    if (list.some(function (c, i) {
      return answers[i].getAttribute("data-unchip") !== c.id || !!answers[i].parentNode.querySelector(".anote") !== !!c.note;
    }) || notes.some(function (n, i) {
      return (topics[i].getAttribute("data-bpc-key") || topics[i].getAttribute("data-tchip")) !== n.key;
    })) return false;
    function text(node, value) { if (node.nodeValue !== value) node.nodeValue = value; }
    list.forEach(function (c, i) {
      var el = answers[i].parentNode;
      text(el.childNodes[1], " " + (c.answer || "note"));
      if (c.note) text(el.querySelector(".anote").firstChild, c.note);
    });
    notes.forEach(function (n, i) { text(topics[i].querySelector(".anote").firstChild, n.value.trim()); });
    return true;
  }
  function renderChips() {
    var pinnedInline = syncVoicePin();
    if (!cchips) return;
    if (inlineEditor()) syncInlineTopics();
    var win = typeof window !== "undefined" ? window : null;
    var active = doc.activeElement;
    var activeField = (win && win.WsCapsules && win.WsCapsules.fieldFor && win.WsCapsules.fieldFor(active)) || active;
    var focused = activeField && activeField.getAttribute("data-close-reason");
    var selection = focused != null ? [activeField.selectionStart, activeField.selectionEnd] : null;
    if (win && win.WsInput && win.WsInput.sweep) win.WsInput.sweep(cchips);
    cchips.textContent = "";
    // Fallback strip chip when the inline .wsc-editor pin is unavailable.
    if (voiceInput && !pinnedInline) {
      cchips.appendChild(makeVoiceChip(false));
    }
    if (!inlineEditor()) chipList().forEach(function (c) {
      var el = doc.createElement("span"), b = doc.createElement("b"), x = doc.createElement("button");
      el.className = "achip";
      applyChipNav(el, answerNav(c), true);
      b.textContent = "(" + c.id + ")";
      el.appendChild(b);
      el.appendChild(doc.createTextNode(" " + (c.answer || "note")));
      if (c.note) {
        var n = doc.createElement("span");
        n.className = "anote";
        n.textContent = c.note;
        el.appendChild(n);
      }
      x.className = "unchip";
      x.setAttribute("data-unchip", c.id);
      x.title = wsT("js.chip.remove");
      x.textContent = "×";
      el.appendChild(x);
      cchips.appendChild(el);
    });
    // A topic note is no item's answer, but a send carries it, so it shows
    // here too: "[topic] text", read from the draft store on every render.
    if (!inlineEditor()) topicNoteEntries().forEach(function (n) {
      var el = doc.createElement("span"), b = doc.createElement("b"), t = doc.createElement("span"), x = doc.createElement("button");
      var tid = wbTopicTarget(n.boardTopic || n.topic);
      el.className = "achip tchip";
      el.setAttribute("data-tchip", n.topic);
      el.setAttribute("data-bpc-key", n.key);
      if (tid) applyChipNav(el, { topic: tid, nav: tid }, true);
      el.title = wsT("js.chip.tnote.open");
      b.textContent = "[" + n.topic + "]";
      el.appendChild(b);
      t.className = "anote";
      t.textContent = n.value.trim();
      el.appendChild(t);
      x.className = "unchip";
      x.setAttribute("data-untchip", n.topic);
      x.setAttribute("data-bpc-key", n.key);
      x.title = wsT("js.chip.tnote.remove");
      x.textContent = "×";
      el.appendChild(x);
      cchips.appendChild(el);
    });
    // A board mention: "[topic] (id)" and the selected text, clipped.
    if (!inlineEditor()) bmentions.forEach(function (m, i) {
      var el = doc.createElement("span"), open = doc.createElement("button"), b = doc.createElement("b"), t = doc.createElement("span"), x = doc.createElement("button");
      el.className = "achip mchip";
      el.title = m.text;
      open.type = "button";
      open.className = "mchip-open";
      applyChipNav(open, mentionNav(m), false);
      b.textContent = "[" + m.topic + "]" + (m.id ? " (" + m.id + ")" : "") + (m.entry ? " " + m.entry : "");
      open.appendChild(b);
      t.className = "anote";
      t.textContent = m.text.replace(/\s+/g, " ");
      open.appendChild(t);
      el.appendChild(open);
      x.type = "button";
      x.className = "unchip";
      x.setAttribute("data-unmchip", String(i));
      x.title = wsT("js.wbmention.remove");
      x.textContent = "×";
      el.appendChild(x);
      cchips.appendChild(el);
    });
    if (!inlineEditor()) renderSelectionChips();
    renderChips.staged?.();
    closeRequests.forEach(function (r) {
      var el = doc.createElement("span"), b = doc.createElement("b"), input = doc.createElement("textarea"), x = doc.createElement("button");
      el.className = "achip close-request-chip";
      b.textContent = wsT("js.closerequest.label", r.topic);
      el.appendChild(b);
      input.className = "close-request-reason";
      input.rows = 1;
      input.value = r.reason;
      input.placeholder = wsT("js.closerequest.reason");
      input.setAttribute("aria-label", wsT("js.closerequest.reasonfor", r.topic));
      input.setAttribute("data-close-reason", r.topic);
      input.addEventListener("input", function () {
        r.reason = input.value;
        r.mentions = input.wsInput ? input.wsInput.getMentions() : [];
        queueDraft();
      });
      el.appendChild(input);
      x.type = "button";
      x.className = "unchip";
      x.setAttribute("data-unclose-request", r.topic);
      x.title = wsT("js.closerequest.remove");
      x.setAttribute("aria-label", x.title);
      x.textContent = "×";
      el.appendChild(x);
      cchips.appendChild(el);
      if (win && win.WsInput) {
        var reasonInst = win.WsInput.attach(input, {
          keymap: "newline-only",
          voice: true,
          onVoiceCommitted: function () { r.voiceInput = true; noteVoiceInputCommitted(); },
          features: {
            markdown: true,
            capsules: true,
            mentions: true,
            topics: true,
            slash: true,
            imagePaste: false,
            longPaste: false,
            listContinuation: true,
            bangMode: false,
            autoGrow: true
          },
          providers: {
            files: typeof fileCandidates === "function" && rid ? fileCandidates : null,
            topics: typeof capsuleTopics === "function" ? capsuleTopics : null,
            commands: typeof commandCandidates === "function" && rid ? commandCandidates : null
          },
          preformattedCommands: true,
          renderCommand: typeof commandRow === "function" ? commandRow : undefined,
          slashMax: 500,
          mentionLabel: wsT("js.mention.label"),
          slashLabel: wsT("js.cmd.label")
        });
        if (reasonInst && r.mentions && r.mentions.length) reasonInst.setMentions(r.mentions);
      }
    });
    // A web card's picked element: its selector and text; a console block:
    // its error count and page. The held message shows the same capsules
    // (dashboard.tmpl achips).
    if (!inlineEditor()) wpicks.forEach(function (p, i) {
      var el = doc.createElement("span"), b = doc.createElement("b"), x = doc.createElement("button");
      var nav = win && win.WsCapsules && win.WsCapsules.navTarget ? win.WsCapsules.navTarget("pick", "", "", { pick: p }) : null;
      el.className = "achip mchip pchip";
      applyChipNav(el, nav, true);
      el.title = p.url + "\n" + p.selector + (p.text ? "\n" + p.text : "");
      b.textContent = p.selector;
      el.appendChild(b);
      if (p.text) {
        var t = doc.createElement("span");
        t.className = "anote";
        t.textContent = p.text;
        el.appendChild(t);
      }
      x.className = "unchip";
      x.setAttribute("data-unwpick", String(i));
      x.title = wsT("js.web.chip.pick.remove");
      x.textContent = "×";
      el.appendChild(x);
      cchips.appendChild(el);
    });
    if (!inlineEditor()) wconsoles.forEach(function (c, i) {
      var el = doc.createElement("span"), b = doc.createElement("b"), t = doc.createElement("span"), x = doc.createElement("button");
      var nav = win && win.WsCapsules && win.WsCapsules.navTarget ? win.WsCapsules.navTarget("console", "", "", { console: c }) : null;
      el.className = "achip mchip cchip";
      applyChipNav(el, nav, true);
      el.title = c.url + "\n" + c.lines.join("\n");
      b.textContent = wsT("js.web.chip.console", c.lines.length);
      el.appendChild(b);
      t.className = "anote";
      t.textContent = c.url;
      el.appendChild(t);
      x.className = "unchip";
      x.setAttribute("data-unwcon", String(i));
      x.title = wsT("js.web.chip.console.remove");
      x.textContent = "×";
      el.appendChild(x);
      cchips.appendChild(el);
    });
    cchips.hidden = !cchips.firstChild;
    if (focused != null) {
      focusCloseRequest(focused);
      var next = (win && win.WsCapsules && win.WsCapsules.fieldFor && win.WsCapsules.fieldFor(doc.activeElement)) || doc.activeElement;
      if (next && next.getAttribute("data-close-reason") === focused) next.setSelectionRange(selection[0], selection[1]);
    }
    if (cimgs) renderImgs();
  }
  function renderSelectionChips() {
    bselections.forEach(function (s, index) {
      var group = doc.createElement("span"), edit = doc.createElement("button"), note = doc.createElement("span"), remove = doc.createElement("button");
      group.className = "selection-bundle achip mchip selection-chip";
      group.setAttribute("role", "group");
      group.setAttribute("aria-label", wsT("js.wbmention.context"));
      edit.type = "button"; edit.className = "mchip-open selection-edit";
      edit.setAttribute("data-selection-edit", String(index));
      applyChipNav(edit, mentionNav(s.mentions && s.mentions[0]), false);
      edit.title = s.mentions.map(function (m) { return m.text; }).join("\n") + (s.comment ? "\n" + s.comment : "");
      edit.setAttribute("aria-label", wsT("js.wbmention.note") + ": " + edit.title);
      s.mentions.forEach(function (m) {
        var source = doc.createElement("span"), b = doc.createElement("b"), text = doc.createElement("span");
        source.className = "selection-source";
        b.textContent = "[" + m.topic + "]" + (m.id ? " (" + m.id + ")" : "") + (m.entry ? " " + m.entry : "");
        text.className = "anote"; text.textContent = m.text.replace(/\s+/g, " ");
        source.appendChild(b); source.appendChild(text);
        if (m.entry) source.setAttribute("data-wb-entry", m.entry);
        edit.appendChild(source);
      });
      note.className = "selection-note"; note.textContent = "✎";
      selectionNote(s, note);
      edit.appendChild(note);
      remove.type = "button"; remove.className = "unchip";
      remove.setAttribute("data-unselection", String(index));
      remove.title = wsT("js.wbmention.remove"); remove.textContent = "×";
      group.appendChild(edit); group.appendChild(remove);
      s.row = doc.createElement("div"); s.row.className = "selection-images";
      group.appendChild(s.row); cchips.appendChild(group);
    });
  }
  function selectionNote(s, note) {
    note.hidden = !s.comment.trim();
    note.title = s.comment;
    note.setAttribute("aria-label", wsT("js.wbmention.note"));
  }
  function dropSelection(index, fromEditor) {
    var s = bselections[index];
    if (!s) return;
    bselections.splice(index, 1);
    if (inlineEditor() && !fromEditor) inlineEditor().remove("mention", s.key);
    if (mpend && mpend.edit === s) {
      if (window.BoardPopupComposer) window.BoardPopupComposer.shared().close("removed");
      hideMention();
    }
    recomputeVoiceInput({ skipRender: true, skipDraft: true });
    s.images.slice().forEach(function (n) {
      var it = imgs.filter(function (p) { return p.n === n; })[0];
      if (it) unattach(it);
    });
    renderChips(); queueDraft();
  }
  function editSelection(index) {
    var s = bselections[index];
    if (!s) return;
    hideMention();
    var row = s.row && s.row.parentNode;
    if (!row && inlineEditor()) row = q(".wsc-mention", inlineEditor().editor).filter(function (n) { return n.getAttribute("data-wsc-key") === s.key; })[0];
    var rect = row ? row.getBoundingClientRect() : { left: 4, bottom: 4 };
    placeMention({ ms: s.mentions, x: rect.left, y: rect.bottom, edit: s, comment: s.comment, commentMentions: s.commentMentions, images: s.images.slice() });
    openSelectionMemo();
  }
