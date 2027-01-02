  // #convo's scroll position has one owner, ConvoScroll (dashboard-convo-scroll.js):
  // it follows the bottom, holds a reading anchor, or runs a smooth jump. Its
  // pixel offset is never snapshotted and written back by scrollState.
  var convo = $("convo"), convoSwapping = 0;
  var ConvoScroll = createConvoScroll(function () {
    var box = entriesBox();
    if (box && evictEntries(box)) histReset();
  });

  // --- layout and tabs (live or saved session conversation) ----------------
  // A saved-history page shares tab/scroll handling, not live controls.
  var grid = $("grid"), gmenu = $("gmenu"), live = cvLive();
  var LAYOUT_KEY = "ws.dashboard.layout", layoutMode = "auto";
  // TAB maps a region to the tab that shows it; PANE names the element whose
  // visibility tells whether a tab is shown in the current view. The panels
  // live in the drawer, whose handle carries their dot instead. Tab and
  // column-tab switching, their dots and the header counts live in
  // dashboard-convo-glue.js.
  var TAB = { entries: "convo", convlive: "convo", board: "board" };
  var PANE = { convo: "convo", board: "bcol" };
  var fpane = $("files"), chead = $("chead"), filesSeen = false, filesTab = null, filesSheet = null;
  function paneShown(id) {
    var el = $(id);
    if (!el || cvOff(id)) return false;
    return paneObserver && Object.prototype.hasOwnProperty.call(paneVisible, id) ? paneVisible[id] : visible(el);
  }
  function tabShown(t) { return paneShown(PANE[t]) || (t === "convo" && paneShown("files")); }
  // swapBoot: a swap boots the page (dashboard-session-swap.js); its geometry
  // reads wait for the read phase (wb/layout-phase.js).
  function revealPanes() {
    if (typeof bootingPanes !== "undefined" && bootingPanes) return;
    syncFilePreview();
    if (swapBoot) {
      if (paneRevealQueued) return;
      paneRevealQueued = true;
      wsReadPhase(function () {
        paneRevealQueued = false;
        var snapshot = readPanes();
        ConvoScroll.pinPhased();
        wsWritePhase(function () { applyPanes(snapshot, true); });
      });
      return;
    }
    applyPanes(readPanes(), false);
  }
  function readPanes() {
    // Every pane's visibility is read (into paneVisible) before any write
    // acts on it: one layout, not one per pane a write before it dirtied.
    var prev = {}, fs = visible(fpane);
    PANES.forEach(function (id) { prev[id] = paneVisible[id]; paneVisible[id] = visible($(id)) && !cvOff(id); });
    paneVisible.files = fs;
    return { prev: prev, files: fs };
  }
  function applyPanes(snapshot, phased) {
    var prev = snapshot.prev, fs = snapshot.files;
    PANES.forEach(function (id) {
      var el = $(id), was = prev[id], shown = paneVisible[id];
      if (el && el.wbScrollOwner && window.WsBoardAnchor) { if (shown && !was && !phased) window.WsBoardAnchor.restore(); } // boot restores the board once
      else if (el === convo) { if (shown && !was && !phased) ConvoScroll.revealed(); }
      else if (shown && Object.prototype.hasOwnProperty.call(paneScroll, id)) el.scrollTop = paneScroll[id];
    });
    if (typeof boardRevealSchedule === "function") boardRevealSchedule(true); // a tab/view switch re-lays out #bcol
    if (!phased) pinConvo();
    if (typeof queueSyncConvoBottom === "function") queueSyncConvoBottom();
    if (!phased) nearTop(); // boot checks after its saved reading position
    Object.keys(PANE).forEach(function (t) { var d = tabDot(t), shown = phased ? paneVisible[PANE[t]] || (t === "convo" && fs) : tabShown(t); if (d && shown) d.classList.remove("on"); });
    var cv = phased ? paneVisible.convo : typeof convoVisible === "function" ? convoVisible() : (typeof paneVisible.convo === "boolean" ? paneVisible.convo : visible(convo));
    if (cv && ctabDot()) ctabDot().classList.remove("on");
    // The Files pane hears each time it comes into view (a tab, a layout,
    // or a resize showed it) and each time it leaves.
    if (fs !== filesSeen && filesTab) {
      var notifyFiles = filesTab;
      if (phased) sessionRaf(function () { if (fs) notifyFiles.shown(); else notifyFiles.hidden(); }, "notifyFiles");
      else if (fs) notifyFiles.shown();
      else notifyFiles.hidden();
    }
    filesSeen = fs;
    if (typeof convMotionRelayout === "function") convMotionRelayout();
  }
  function setLayout() {
    layoutMode = "auto";
    if (grid) {
      grid.setAttribute("data-layout", "auto");
      // Mirror layout state for rules outside the grid rather than a body
      // :has() that invalidates the document on chip mutations.
      doc.body.setAttribute("data-dashboard-layout", "auto");
    }
    if (live || worktree) revealPanes();
    if (cardBoard) window.WsCards.relayout({ phased: swapBoot, syncPrefs: true });
  }
  // Input mode: which key sends. "enter" (the default) sends on Enter and
  // adds a line on Shift+Enter; "mod" sends on Ctrl/Cmd+Enter and Enter adds
  // a line. In "enter" mode, Shift+Enter or multiline input temporarily
  // switches to multiline send (Ctrl/Cmd+Enter) until send, single-line/empty,
  // or revert.
  var INPUT_KEY = "ws.dashboard.input", inputMode = "enter";
  var autoMultiline = false, autoMultilineReverted = false;
  var isMacPlatform = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent || "");
  var HINT = { enter: wsT("js.hint.enter"), mod: wsT("js.hint.mod") };
  function effectiveInputMode() { return inputMode === "mod" || autoMultiline ? "mod" : "enter"; }
  function sendChordLabel() { return isMacPlatform ? "\u2318+Enter" : "Ctrl+Enter"; }
  function sendKbdLabel() { return isMacPlatform ? "\u2318+\u21b5" : "Ctrl+\u21b5"; }
  function syncSendButtonLabel() {
    var btn = $("csend");
    if (!btn || (typeof bangMode === "function" && bangMode())) return;
    var label = typeof leadWorking === "function" && leadWorking() ? wsT("js.composer.send.busy") : (effectiveInputMode() === "mod" ? wsT("js.composer.send.key", sendChordLabel()) : wsT("js.composer.send"));
    if (btn.title !== label) btn.title = label;
    if (btn.getAttribute("aria-label") !== label) btn.setAttribute("aria-label", label);
  }
  function syncAutoMultilineUI() {
    var active = inputMode === "enter" && autoMultiline;
    var btn = $("csend"), kbd = $("csend-kbd"), rev = $("csend-revert");
    if (btn) btn.classList.toggle("is-multiline", active);
    if (kbd) {
      if (active) {
        var kl = sendKbdLabel();
        if (kbd.textContent !== kl) kbd.textContent = kl;
      }
      if (kbd.hidden !== !active) kbd.hidden = !active;
    }
    if (rev && rev.hidden !== !active) rev.hidden = !active;
    syncSendButtonLabel();
    if (typeof bangHistSyncMode === "function") bangHistSyncMode();
  }
  function setAutoMultiline(on) {
    var next = !!(on && inputMode === "enter");
    if (next) autoMultilineReverted = false;
    if (next === autoMultiline) return;
    autoMultiline = next;
    syncAutoMultilineUI();
  }
  function resetAutoMultiline() {
    autoMultilineReverted = false;
    if (autoMultiline) setAutoMultiline(false);
  }
  function revertAutoMultiline() {
    var v = typeof ctext !== "undefined" && ctext && typeof ctext.value === "string" ? ctext.value : "";
    autoMultilineReverted = v.indexOf("\n") !== -1;
    if (autoMultiline) setAutoMultiline(false);
    if (typeof ctext !== "undefined" && ctext && ctext.focus) ctext.focus();
  }
  function syncAutoMultilineFromValue() {
    if (inputMode !== "enter") {
      autoMultilineReverted = false;
      if (autoMultiline) setAutoMultiline(false);
      return;
    }
    var v = typeof ctext !== "undefined" && ctext && typeof ctext.value === "string" ? ctext.value : "";
    if (!v || v.indexOf("\n") === -1) {
      autoMultilineReverted = false;
      if (autoMultiline) setAutoMultiline(false);
      return;
    }
    if (!autoMultiline && !autoMultilineReverted && v.replace(/^\n+|\n+$/g, "").indexOf("\n") !== -1) setAutoMultiline(true);
  }
  function setInput(v) {
    inputMode = v === "mod" ? "mod" : "enter";
    if (inputMode === "mod") { autoMultiline = false; autoMultilineReverted = false; }
    q(".gmenu [data-input]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-input") === inputMode)); });
    var t = $("ctext");
    if (t) { t.placeholder = HINT[inputMode]; growCtext(); }
    syncAutoMultilineUI();
  }
  function setStageFill(v, user) {
    var next = parseStageFill(v);
    var changed = next !== stageFill || root.hasAttribute("data-stage-fill") !== next;
    stageFill = next;
    if (root.hasAttribute("data-stage-fill") !== next) root.toggleAttribute("data-stage-fill", next);
    q(".board-stage-fill").forEach(function (b) { b.setAttribute("aria-pressed", String(next)); });
    if (user) save(STAGE_FILL_KEY, next ? "1" : "0");
    if (!changed && !user) return;
    doc.dispatchEvent(new CustomEvent("ws-stage-fill", { detail: { fill: next } }));
    if (typeof galNarrow !== "undefined" && galNarrow && typeof queueGallery === "function") queueGallery();
    if (user && framed) shPost("settings", { layout: layoutMode, input: inputMode, stageFill: stageFill, extraMotion: extraMotion });
  }
  function toggleStageFill() { setStageFill(!stageFill, true); }
  function setExtraMotion(v, user) {
    var next = parseExtraMotion(v);
    var attr = next ? "on" : "off";
    var changed = next !== extraMotion || root.getAttribute("data-extra-motion") !== attr;
    extraMotion = next;
    if (root.getAttribute("data-extra-motion") !== attr) root.setAttribute("data-extra-motion", attr);
    q(".gmenu [data-extra-motion]").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-extra-motion") === attr));
    });
    if (user) save(EXTRA_MOTION_KEY, attr);
    if (!changed && !user) return;
    doc.dispatchEvent(new CustomEvent("ws-extra-motion", { detail: { enabled: next } }));
    if (user && framed) shPost("settings", { layout: layoutMode, input: inputMode, stageFill: stageFill, extraMotion: extraMotion });
    if (user && shell) shFrames.forEach(shSettings);
  }
  if (live || worktree) {
    // "auto" crosses its breakpoint on a resize without a click.
    window.addEventListener("resize", revealPanes);
  }
  // Storage synchronizes other tabs. The shell also sends its in-memory
  // choice to frames, so denied/full storage never prevents immediate use.
  window.addEventListener("storage", function (e) {
    if (e.key === INPUT_KEY) setInput(e.newValue);
    if (e.key === STAGE_FILL_KEY || e.key === null) {
      setStageFill(parseStageFill(e.key === null ? load(STAGE_FILL_KEY) : e.newValue));
      if (window.WsCards && window.WsCards.bound && window.WsCards.bound() && typeof window.WsCards.relayout === "function") window.WsCards.relayout();
      if (shell) shFrames.forEach(shSettings);
    }
    if (e.key === "ws.dashboard.bgal.w" || e.key === "ws.dashboard.convow" || e.key === null) {
      if (window.WsCards && window.WsCards.bound && window.WsCards.bound() && typeof window.WsCards.relayout === "function") window.WsCards.relayout({ syncPrefs: true });
    }
    if (e.key === EXTRA_MOTION_KEY || e.key === null) {
      setExtraMotion(e.key === null ? load(EXTRA_MOTION_KEY) : e.newValue);
      if (shell) shFrames.forEach(shSettings);
    }
  });
  // Language: the choice lives in a cookie the server reads, so every page,
  // its stream, and its history render in it from the first byte. An empty
  // value deletes the cookie and follows the browser again. The page shows
  // the new language after a reload, which waits while a draft is held.
  var LANG_COOKIE = "ws_dashboard_lang";
  function markLang() {
    var pref = root.getAttribute("data-langpref") || "";
    var sel = $("glang");
    if (sel) sel.value = pref;
  }
  function setLang(v) {
    doc.cookie = LANG_COOKIE + "=" + encodeURIComponent(v) + "; Path=/; SameSite=Lax; Max-Age=" + (v ? 31536000 : 0);
    root.setAttribute("data-langpref", v);
    markLang();
    if (holdsDraft() || (shell && shDrafts())) {
      if (shell) toast(wsT("js.banner.lang"));
      else banner(wsT("js.banner.lang"));
    }
    else if (framed) window.parent.location.reload();
    else location.reload();
  }
  markLang();
  if ($("glang")) $("glang").addEventListener("change", function () { setLang(this.value); });

  // Theme: the choice lives in a cookie the server reads, so the root's
  // data-theme, and each topic-body frame's, is right from the first byte; no
  // cookie (or any value but light) is dark. A change sets the attribute and
  // the cookie, posts the theme to the body frames (separate documents), and
  // redraws the drawn diagrams: the stylesheets do the rest, with no reload.
  var THEME_COOKIE = "ws_dashboard_theme";
  function markTheme() {
    var cur = root.getAttribute("data-theme") === "light" ? "light" : "dark";
    q(".gmenu [data-theme-set]").forEach(function (b) { b.setAttribute("aria-pressed", String(b.getAttribute("data-theme-set") === cur)); });
  }
  // setTheme picks the theme v; a framed page also hands it to the shell,
  // which passes it on to its other frames (quiet: the shell's own pass).
  function setTheme(v, quiet) {
    if (v !== "light") v = "dark";
    if (framed && !quiet) shPost("theme", { theme: v });
    if (shell && !quiet) shBroadcastTheme(v);
    doc.cookie = THEME_COOKIE + "=" + v + "; Path=/; SameSite=Lax; Max-Age=31536000";
    root.setAttribute("data-theme", v);
    markTheme();
    // The installed app's title bar takes the theme's colour (pwa.go pwaHead).
    q('meta[name="theme-color"]').forEach(function (m) { m.setAttribute("content", v === "light" ? "#f3f3f0" : "#141518"); });
    q("iframe.doc-frame").forEach(postTheme);
    if (window.mermaid && q("pre.mermaid[data-processed]").length) window.wbMermaid();
  }
  function postDoc(f, message) {
    var key = f.getAttribute("data-doc-key");
    if (!key || key !== f.getAttribute("data-doc") || !f.contentWindow) return;
    message.docKey = key;
    f.contentWindow.postMessage(message, "*");
  }
  function postTheme(f) {
    postDoc(f, { wbDoc: "theme", theme: root.getAttribute("data-theme") === "light" ? "light" : "dark", maximized: !!f.closest("[data-max]") });
  }
  markTheme();

  // Board answers.
  // A board swap replaces the answer form; picks, notes, and checked
  // acknowledgements carry over by item number to the items still on the new
  // board, and the whiteboard form script rebuilds the reply line from them.
  function pickKey(b) { return (b.getAttribute("data-opt") || "") + "|" + (b.getAttribute("data-v") || ""); }
  function triggerTopic(el) {
    var topic = el.getAttribute("data-topic");
    if (topic) return topic;
    var key = el.getAttribute("data-bpc-key") || "";
    if (key.indexOf("topic:") === 0) return key.slice(6);
    var sec = el.closest && el.closest("section.topic[data-topic]");
    return sec ? sec.getAttribute("data-topic") : "";
  }
  function readAnswers(el) {
    var out = {}, notes = window.WsBoardNotes;
    q(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]", el).forEach(function (item) {
      var id = item.getAttribute("data-id"), s = {}, note = notes && notes.get("item:" + id);
      var box = item.querySelector("label.ack > input, label.ck > input");
      var pick = item.querySelector('.opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"]');
      if (pick) s.pick = pickKey(pick);
      if (note && note.text) {
        s.note = note.text;
        if (note.capsules && note.capsules.length) s.capsules = note.capsules;
        if (note.voiceInput) s.voiceInput = true;
      }
      if (box && box.checked) s.checked = true;
      if (item.hasAttribute("data-no")) s.no = true;
      if (s.pick || s.note || s.checked || s.no) out[id] = s;
    });
    // Topic notes keep the existing answer-map namespace for old drafts.
    q(".tnote-toggle[data-bpc-key], .tnote-toggle[data-topic]", el).forEach(function (trigger) {
      var topic = triggerTopic(trigger), note = topic && notes && notes.get("topic:" + topic);
      if (!note || !note.text) return;
      var saved = { note: note.text };
      if (note.capsules && note.capsules.length) saved.capsules = note.capsules;
      if (note.voiceInput) saved.voiceInput = true;
      out["t:" + topic] = saved;
    });
    q(".wb-entry[data-panel]", el).forEach(function (panel) {
      var topic = triggerTopic(panel), key = "panel:" + topic + ":" + panel.getAttribute("data-panel");
      var note = notes && notes.get(key);
      if (!topic || !note || !note.text) return;
      var saved = { note: note.text };
      if (note.capsules && note.capsules.length) saved.capsules = note.capsules;
      if (note.mentions && note.mentions.length) saved.mentions = note.mentions;
      if (note.voiceInput) saved.voiceInput = true;
      out[key] = saved;
    });
    return out;
  }
  function boardCanonicalItem(topic, id) {
    if (!topic || !topic.querySelectorAll) return null;
    var items = topic.querySelectorAll(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
    for (var i = 0; i < items.length; i++) {
      if (items[i].getAttribute("data-id") === id) return items[i];
    }
    return null;
  }
  function boardChoiceResets(previousTopic, nextTopic, saved) {
    var resets = Object.create(null);
    Object.keys(saved || {}).forEach(function (id) {
      if (!saved[id] || (!saved[id].pick && !saved[id].no)) return;
      var before = boardCanonicalItem(previousTopic, id), after = boardCanonicalItem(nextTopic, id);
      if (before && after && before.outerHTML !== after.outerHTML) resets[id] = true;
    });
    return resets;
  }
  // setCheckNo presses or releases a check row's x, as the whiteboard form
  // script does: the row carries data-no while it stages "no".
  function setCheckNo(item, on) {
    var b = item.querySelector("button.no-toggle");
    if (!b) return false;
    var pressed = on ? "true" : "false", changed = false;
    if (b.getAttribute("aria-pressed") !== pressed) { b.setAttribute("aria-pressed", pressed); changed = true; }
    if (on) { if (!item.hasAttribute("data-no")) { item.setAttribute("data-no", ""); changed = true; } }
    else if (item.hasAttribute("data-no")) { item.removeAttribute("data-no"); changed = true; }
    return changed;
  }
  function writeAnswers(el, saved, choiceResets) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("dash", "writeAnswers") : null;
    try {
      var changedIds = [], hints = {}, notes = window.WsBoardNotes, noteScopes = [];
      function restoreNote(key, value, scope) {
        var old = notes.get(key), changed = !old ? !!value.text.trim() :
          old.text !== value.text || !!old.voiceInput !== value.voiceInput ||
          JSON.stringify(old.capsules || []) !== JSON.stringify(value.capsules) ||
          (value.mentions !== undefined && JSON.stringify(old.mentions || []) !== JSON.stringify(value.mentions)) ||
          (value.topic !== undefined && old.topic !== value.topic);
        if (changed) notes.set(key, value);
        // Even an unchanged store entry may belong to newly mounted markup.
        if (noteScopes.indexOf(scope) < 0) noteScopes.push(scope);
        return changed;
      }
      q(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]", el).forEach(function (item) {
        var id = item.getAttribute("data-id");
        var s = saved[id], changed = false;
        if (!s) return;
        var box = item.querySelector("label.ack > input, label.ck > input");
        if (s.pick && !(choiceResets && choiceResets[id])) q(".opt[data-opt], .btn[data-v]", item).forEach(function (b) { if (pickKey(b) === s.pick && b.getAttribute("aria-pressed") !== "true") { b.setAttribute("aria-pressed", "true"); changed = true; } });
        if (choiceResets && choiceResets[id]) {
          boardChoiceResetNotice(item);
          queueDraft();
        }
        if (notes && Object.prototype.hasOwnProperty.call(s, "note")) {
          var section = item.closest("section.topic[data-topic]");
          changed = restoreNote("item:" + id, { text: s.note || "", capsules: s.capsules || [], voiceInput: !!s.voiceInput, topic: section ? section.getAttribute("data-topic") : "" }, item) || changed;
        }
        if (box && s.checked && !box.checked) { box.checked = true; changed = true; }
        if (s.no && !(choiceResets && choiceResets[id]) && setCheckNo(item, true)) changed = true;
        if (changed) {
          changedIds.push(id);
          hints[id] = { openEl: item, skipVirtual: true };
        }
      });
      q(".tnote-toggle[data-bpc-key], .tnote-toggle[data-topic]", el).forEach(function (trigger) {
        var topic = triggerTopic(trigger), s = topic && saved["t:" + topic];
        if (notes && s) restoreNote("topic:" + topic, { text: s.note || "", capsules: s.capsules || [], voiceInput: !!s.voiceInput }, trigger.closest(".tophead") || trigger.parentNode);
      });
      q(".wb-entry[data-panel]", el).forEach(function (panel) {
        var topic = triggerTopic(panel), key = "panel:" + topic + ":" + panel.getAttribute("data-panel"), s = saved[key];
        if (notes && topic && s) restoreNote(key, {
          text: s.note || "", capsules: s.capsules || [], mentions: s.mentions || [], voiceInput: !!s.voiceInput
        }, panel);
      });
      if (notes) noteScopes.forEach(function (scope) { notes.syncPills(scope); });
      if (changedIds.length && typeof syncWbUpdateItems === "function") syncWbUpdateItems(changedIds, hints);
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  // A board swap waits while the user is typing in the answer form, and
  // lands when the focus leaves it.
  var deferred = null;
  function editing() {
    if (window.BoardPopupComposer && window.BoardPopupComposer.shared().isOpen()) return true;
    if (window.WsTopicReply && window.WsTopicReply.isOpen()) return true;
    var a = doc.activeElement;
    return !!(a && inBoard(a) && (a.tagName === "INPUT" || a.tagName === "TEXTAREA" || a.isContentEditable));
  }
  doc.addEventListener("focusout", function () {
    if (!deferred) return;
    setTimeout(function () {
      if (!deferred || editing()) return;
      var d = deferred;
      deferred = null;
      boardSwapIsolated(d.hash, d.html, true, false);
    }, 0);
  });

