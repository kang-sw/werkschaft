// Composer web references and topic note controls.
  // --- web picks: what a web card (webcard.js) attaches -------------------------
  // A picked element and a console block are chips beside the mentions,
  // sent as the message's picks and consoles. The inbox refuses a send over
  // its caps whole (WEB_PICKS picks, WEB_CONSOLES console blocks), so the
  // composer takes no more than that and says so. A cancel or a stored
  // draft brings them back as they were, even past a cap: the send then
  // says why, and nothing is lost.
  var WEB_PICKS = 50, WEB_CONSOLES = 10;
  function addWebPick(p) {
    if (wpicks.length + inlineRows("pick").length >= WEB_PICKS) { noteWarn(wsT("js.web.cap.picks", WEB_PICKS)); return false; }
    if (inlineEditor()) inlineEditor().insertCapsule("pick", { label: p.selector, anchor: "[pick:" + p.selector + "]", plain: p.selector + (p.text ? " " + p.text : ""), pick: p });
    else wpicks = wpicks.concat([p]);
    renderChips();
    queueDraft();
    return true;
  }
  function addWebConsole(c) {
    if (wconsoles.length + inlineRows("console").length >= WEB_CONSOLES) { noteWarn(wsT("js.web.cap.consoles", WEB_CONSOLES)); return false; }
    if (inlineEditor()) inlineEditor().insertCapsule("console", { label: "console ×" + c.lines.length, anchor: "[console:" + c.url + "]", plain: "console ×" + c.lines.length + " " + c.url, console: c });
    else wconsoles = wconsoles.concat([c]);
    renderChips();
    queueDraft();
    return true;
  }
  // Public Pass 2 hooks. The editor remembers the last caret when a board
  // control takes focus; callers pass semantic data, never DOM ranges.
  function addPanelMention(ref) {
    if (!ref || !ref.topic || !/^p[1-9][0-9]*$/.test(ref.panel || "")) return null;
    var label = ref.panel + " · " + (ref.recap || ref.topic);
    var mention = { topic: ref.topic, text: label };
    if (/^e[1-9][0-9]*$/.test(ref.entry || "")) mention.entry = ref.entry;
    var wbTopic = typeof wbTopicTarget === "function" ? wbTopicTarget(ref.topic) : "";
    var payload = { label: label, anchor: "{{" + ref.panel + "}}", plain: "[" + label + "]", mention: mention,
      panel: ref.panel, entry: ref.entry || "", recap: ref.recap || "" };
    if (wbTopic) { payload.wbTopic = wbTopic; payload.wbNav = ref.panel || mention.entry || wbTopic; }
    if (inlineEditor()) return inlineEditor().insertCapsule("mention", payload);
    bmentions.push(mention); renderChips(); queueDraft(); return mention;
  }
  function addTicketMention(ref) {
    if (!ref || !/^[0-9]{6}-[a-z0-9][a-z0-9-]*$/.test(ref.stem || "")) return null;
    var payload = { label: "#" + ref.stem, anchor: "[ticket:" + ref.stem + "]", plain: "[" + ref.stem + "] " + (ref.title || ""),
      stem: ref.stem, title: ref.title || "", status: ref.status || "", path: ref.path || "" };
    if (inlineEditor()) return inlineEditor().insertCapsule("ticket", payload);
    ctext.value += (ctext.value ? " " : "") + payload.anchor; queueDraft(); return payload;
  }
  // addTopicMention puts one whole-topic mention in the composer: the inline
  // capsule when the rich editor is live, else the legacy chip. A topic already
  // mentioned is not added twice; either way the composer takes focus.
  function isTopicMention(m, topic) {
    return !!m && m.topic === topic && !m.entry && !m.id;
  }
  function addTopicMention(ref) {
    var topic = ref && typeof ref.topic === "string" ? ref.topic : "";
    if (!topic) return null;
    var text = (typeof ref.label === "string" && ref.label) || topic;
    var found = null;
    if (inlineEditor()) {
      inlineRows("mention").some(function (r) { if (r.payload && isTopicMention(r.payload.mention, topic)) { found = r; return true; } return false; });
      if (!found) {
        var wbTopic = typeof wbTopicTarget === "function" ? wbTopicTarget(topic) : "";
        var payload = { label: "[" + text + "]", anchor: "[mention:" + topic + "]", plain: "[" + topic + "] " + text, mention: { topic: topic, text: text } };
        if (wbTopic) { payload.wbTopic = wbTopic; payload.wbNav = wbTopic; }
        found = inlineEditor().insertCapsule("mention", payload);
      }
    } else {
      bmentions.some(function (m) { if (isTopicMention(m, topic)) { found = m; return true; } return false; });
      if (!found) { found = { topic: topic, text: text }; bmentions.push(found); renderChips(); queueDraft(); }
    }
    if (typeof setTab === "function" && typeof grid !== "undefined" && grid && typeof tabShown === "function" && !tabShown("convo")) setTab("convo");
    if (typeof setCtab === "function" && typeof grid !== "undefined" && grid) setCtab("convo");
    if (ctext && typeof ctext.focus === "function") ctext.focus();
    return found;
  }
  window.WsComposer = Object.assign(window.WsComposer || {}, { addPanelMention: addPanelMention, addTicketMention: addTicketMention, addTopicMention: addTopicMention });
  // The @ button in a chat whiteboard summary card's bar mentions that topic.
  document.addEventListener("click", function (e) {
    var btn = e.target && e.target.closest && e.target.closest("button[data-wb-mention-topic]");
    if (!btn || e.button !== 0) return;
    e.preventDefault(); e.stopPropagation();
    addTopicMention({ topic: btn.getAttribute("data-wb-mention-topic"), label: btn.getAttribute("data-wb-mention-label") });
  });
  // validPicks and validConsoles keep the well-formed entries of a list a
  // cancel or a stored draft returned.
  function validPicks(list) {
    return (Array.isArray(list) ? list : []).filter(function (p) {
      return p && typeof p.url === "string" && p.url && typeof p.selector === "string" && p.selector && (p.text == null || typeof p.text === "string");
    }).map(function (p) { return { url: p.url, selector: p.selector, text: p.text || "" }; });
  }
  function validConsoles(list) {
    return (Array.isArray(list) ? list : []).filter(function (c) {
      return c && typeof c.url === "string" && c.url && Array.isArray(c.lines);
    }).map(function (c) {
      return { url: c.url, lines: c.lines.filter(function (l) { return typeof l === "string" && l.trim(); }) };
    }).filter(function (c) { return c.lines.length; });
  }
  // Topic identity stays in the store even while its board card is unmounted.
  function hasBoardTopicSection(name) {
    return !!(name && boardQ("section.topic[data-topic]").some(function (el) {
      return el.getAttribute("data-topic") === name;
    }));
  }
  function parseTypedNoteKey(key) {
    if (typeof key !== "string" || !key) return null;
    if (key.indexOf("topic:") === 0) {
      var topic = key.slice(6);
      return { key: key, kind: "topic", topic: topic, id: "", wireTopic: topic };
    }
    if (key.indexOf("panel:") === 0) {
      var split = key.lastIndexOf(":");
      if (split > 6) {
        var panelTopic = key.slice(6, split), panelId = key.slice(split + 1);
        return { key: key, kind: "panel", topic: panelTopic, id: panelId, wireTopic: panelTopic + "#" + panelId };
      }
    }
    if (key.indexOf("item:") === 0) {
      return { key: key, kind: "item", topic: "", id: key.slice(5), wireTopic: "" };
    }
    return null;
  }
  function boardNoteMeta(ref) {
    if (ref && typeof ref === "object") {
      if (typeof ref.key === "string" && ref.key) {
        var objParsed = parseTypedNoteKey(ref.key);
        if (objParsed) return objParsed;
      }
      if (ref.kind === "panel" && ref.boardTopic && ref.id) {
        return { key: "panel:" + ref.boardTopic + ":" + ref.id, kind: "panel", topic: ref.boardTopic, id: ref.id, wireTopic: ref.boardTopic + "#" + ref.id };
      }
      ref = (typeof ref.boardTopic === "string" && ref.boardTopic) || (typeof ref.topic === "string" && ref.topic) || "";
    }
    var name = typeof ref === "string" ? ref : "";
    if (!name) return { key: "", kind: "", topic: "", id: "", wireTopic: "" };
    var store = window.WsBoardNotes;
    var typed = parseTypedNoteKey(name);
    if (typed) {
      if ((!store || !store.get(typed.key)) && (hasBoardTopicSection(name) || (store && store.get("topic:" + name)))) {
        return { key: "topic:" + name, kind: "topic", topic: name, id: "", wireTopic: name };
      }
      return typed;
    }
    var match = /^(.*)#(p[0-9]+)$/.exec(name);
    if (match && match[1] && !hasBoardTopicSection(name) && !(store && store.get("topic:" + name))) {
      return { key: "panel:" + match[1] + ":" + match[2], kind: "panel", topic: match[1], id: match[2], wireTopic: name };
    }
    return { key: "topic:" + name, kind: "topic", topic: name, id: "", wireTopic: name };
  }
  function boardNoteKey(ref) {
    return boardNoteMeta(ref).key;
  }
  function topicNote(ref) {
    var key = boardNoteKey(ref);
    return key && window.WsBoardNotes ? window.WsBoardNotes.get(key) : null;
  }
  function topicNoteEntries() {
    return window.WsBoardNotes ? window.WsBoardNotes.entries().filter(function (entry) {
      return (entry.key.indexOf("topic:") === 0 || entry.key.indexOf("panel:") === 0) && entry.text.trim();
    }).map(function (entry) {
      var isPanel = entry.key.indexOf("panel:") === 0, split = isPanel ? entry.key.lastIndexOf(":") : -1;
      var boardTopic = entry.topic || (isPanel && split > 6 ? entry.key.slice(6, split) : entry.key.slice(6));
      var id = entry.id || (isPanel && split > 6 ? entry.key.slice(split + 1) : "");
      return { key: entry.key, kind: isPanel ? "panel" : "topic", topic: isPanel ? boardTopic + "#" + id : boardTopic, boardTopic: boardTopic, id: id, value: entry.text, voiceInput: !!entry.voiceInput };
    }) : [];
  }
  function wireTopicNotes(list) {
    var out = [], byTopic = Object.create(null);
    (list || []).forEach(function (n) {
      var note = String(n && (n.value !== undefined ? n.value : n.note) || "").trim();
      if (!n || !n.topic || !note) return;
      if (Object.prototype.hasOwnProperty.call(byTopic, n.topic)) out[byTopic[n.topic]].note += "\n" + note;
      else { byTopic[n.topic] = out.length; out.push({ topic: n.topic, note: note }); }
    });
    return out;
  }
  function syncBoardNote(target, change) {
    change = change || {};
    var board = region("board"), section = target && target.closest("section.topic[data-topic]");
    var item = target && target.closest(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
    var parsed = change.key ? parseTypedNoteKey(change.key) : null;
    var topic = change.topic || (parsed && parsed.topic) || section && section.getAttribute("data-topic") || "";
    var itemId = change.itemId || (parsed && parsed.kind === "item" ? parsed.id : "") || item && item.getAttribute("data-id") || "";
    var key = change.key || (itemId ? "item:" + itemId : topic ? "topic:" + topic : "");
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(board);
    var fire = target || (topic && boardQ("section.topic[data-topic]").filter(function (el) { return el.getAttribute("data-topic") === topic; })[0]) || board;
    if (fire) fire.dispatchEvent(new CustomEvent("wb:note-change", {
      bubbles: true, detail: { key: key, topic: topic, itemId: itemId, reason: change.reason || "change" }
    }));
    if (window.wbBuildReply) window.wbBuildReply();
  }
  function clearTopicNote(ref) {
    var meta = boardNoteMeta(ref);
    if (!meta.key) return;
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.currentTarget();
    if (target && target.key === meta.key) popup.close("removed");
    if (window.WsTopicReply && window.WsTopicReply.collapseIfKey) window.WsTopicReply.collapseIfKey(meta.key, "removed");
    if (window.WsBoardNotes) window.WsBoardNotes.delete(meta.key);
    syncBoardNote(null, { key: meta.key, topic: meta.topic, reason: "clear" });
  }
  // Closing preserves the topic draft and releases deferred board replacement.
  function closeTopicNotes() {
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.currentTarget();
    if (target && (target.kind === "topic" || target.kind === "panel")) popup.close("topic-notes");
    if (window.WsTopicReply && window.WsTopicReply.isOpen()) window.WsTopicReply.collapse("topic-notes");
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(region("board"));
  }
  // focusTopicNote(ref, opts): explicit chip/capsule/pen actions open the
  // note editor (default). Alert and hash navigation pass opts.open === false
  // (or opts.revealOnly) to reveal and focus the topic section only — they
  // must never synthesize a pen click or re-focus an open note editor.
  function focusTopicNote(ref, opts) {
    var revealOnly = !!(opts && (opts.open === false || opts.revealOnly));
    var meta = boardNoteMeta(ref);
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (gate && !gate(function () { focusTopicNote(ref, opts); }, { topic: meta.topic })) return;
    var topic = boardQ("section.topic[data-topic]").filter(function (el) { return el.getAttribute("data-topic") === meta.topic; })[0] || null;
    if (!topic) return;
    if (live && !tabShown("board")) setTab("board");
    var navigate = revealOnly && window.wbHistory && window.wbHistory.navigate;
    if (!navigate && window.WsCards && window.WsCards.activate) window.WsCards.activate(topic);
    if (window.WsCards && window.WsCards.unfoldTopic) window.WsCards.unfoldTopic(topic);
    if (navigate) window.wbHistory.navigate(topic, { alignBottom: true, behavior: "instant", keep: !!gate });
    else {
      var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(topic);
      if (card) anchor.select(card, { smooth: false, keep: !!gate, alignBottom: revealOnly });
      else {
        var scrollFallback = function () {
          if (topic.isConnected !== false) topic.scrollIntoView({ block: "nearest", behavior: "instant" });
        };
        if (typeof wsWritePhase === "function" && typeof wsReadPhase === "function") wsWritePhase(scrollFallback);
        else scrollFallback();
      }
    }
    if (revealOnly) {
      topic.setAttribute("tabindex", "-1");
      topic.focus({ preventScroll: true });
      return;
    }
    function finishNoteOpen() {
      if (topic.isConnected === false) return;
      var popup = window.BoardPopupComposer && ensureBoardPopup();
      if (popup && popup.isOpen() && popup.currentTarget()?.key === meta.key) {
        popup.getEditorElement().focus({ preventScroll: true });
        return;
      }
      var pen = meta.kind === "panel" ? Array.from(topic.querySelectorAll("button.pfmention")).find(function (el) { return el.getAttribute("data-bpc-key") === meta.key; }) : topic.querySelector(".tnote-toggle");
      if (pen) pen.click();
      else { topic.setAttribute("tabindex", "-1"); topic.focus({ preventScroll: true }); }
    }
    if (typeof wsWritePhase === "function" && typeof wsReadPhase === "function") wsWritePhase(finishNoteOpen);
    else finishNoteOpen();
  }
  function parseTopicHash(h) {
    var raw = typeof h === "string" ? h : location.hash;
    if (raw.indexOf("#ws-topic=") !== 0) return "";
    try { return decodeURIComponent(raw.slice("#ws-topic=".length)).trim(); } catch (e) { return ""; }
  }
  var pendingTopicHash = null;
  function topicJumpFromHash(h) {
    var hash = h !== undefined ? h : location.hash;
    var name = parseTopicHash(hash), native = /^#topic-(?:[0-9a-f]{2})+$/.test(hash);
    if (pendingTopicHash) pendingTopicHash();
    if (!name && !native) return false;
    // A cached shell frame receives the hash before its shown message.
    // Resolve the latest request after showRegions and gallery relayout.
    if (shHidden) {
      var cancel = sessionScoped(function () {
        doc.removeEventListener("ws-page-visibility", shown);
        pendingTopicHash = null;
      });
      function shown() {
        if (shHidden) return;
        doc.removeEventListener("ws-page-visibility", shown);
        sessionRaf(function () { if (pendingTopicHash === clear) topicJumpFromHash(hash); }, "topicJumpFromHash");
      }
      function clear() { cancel(); sessionUnscope(cancel); }
      pendingTopicHash = clear;
      doc.addEventListener("ws-page-visibility", shown);
      return true;
    }
    if (native) return !!boardJump(hash.slice(1));
    focusTopicNote(name, { revealOnly: true });
    if (location.hash.indexOf("#ws-topic=") === 0 && window.history && typeof window.history.replaceState === "function") {
      try { window.history.replaceState(null, "", location.pathname + location.search); } catch (e) {}
    }
    return true;
  }
  if (typeof window !== "undefined") {
    window.wsTopicJumpFromHash = topicJumpFromHash;
    window.addEventListener("hashchange", function () { topicJumpFromHash(); });
  }
  // boardAnswers is the answer block the chips make (answers.js, the
  // grammar the board's copy-answers and the server's delivered message use).
  function boardAnswers() {
    if (cchips) return window.wbAnswers.block(chipList(), []);
    // A keystroke's reply build may still wait for its frame (form.js).
    if (window.wbFlushReply) window.wbFlushReply();
    var b = region("board"), r = b && b.querySelector("#reply-text");
    return r ? r.value.trim() : "";
  }
  // The composer's outcomes show as toasts, so the composer keeps no row
  // for them: noteWarn for a failure or warning, noteOk for a success.
  function noteWarn(text) { if (window.WsToast) window.WsToast.show(text, { kind: "warn" }); }
  function noteOk(text) { if (window.WsToast) window.WsToast.show(text); }
