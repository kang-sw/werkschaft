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
  window.WsComposer = Object.assign(window.WsComposer || {}, { addPanelMention: addPanelMention, addTicketMention: addTicketMention });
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
  function boardNoteKey(name) {
    var match = /^(.*)#(p[0-9]+)$/.exec(name);
    return match ? "panel:" + match[1] + ":" + match[2] : "topic:" + name;
  }
  function topicNote(name) {
    return window.WsBoardNotes ? window.WsBoardNotes.get(boardNoteKey(name)) : null;
  }
  function syncBoardNote(target, change) {
    change = change || {};
    var board = region("board"), section = target && target.closest("section.topic[data-topic]");
    var item = target && target.closest(".card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]");
    var topic = change.topic || section && section.getAttribute("data-topic") || "";
    var itemId = change.itemId || item && item.getAttribute("data-id") || "";
    var key = change.key || (itemId ? "item:" + itemId : topic ? "topic:" + topic : "");
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(board);
    var fire = target || (topic && boardQ("section.topic[data-topic]").filter(function (el) { return el.getAttribute("data-topic") === topic; })[0]) || board;
    if (fire) fire.dispatchEvent(new CustomEvent("wb:note-change", {
      bubbles: true, detail: { key: key, topic: topic, itemId: itemId, reason: change.reason || "change" }
    }));
    if (window.wbBuildReply) window.wbBuildReply();
  }
  function clearTopicNote(name) {
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.currentTarget();
    if (target && target.key === boardNoteKey(name)) popup.close("removed");
    if (window.WsBoardNotes) window.WsBoardNotes.delete(boardNoteKey(name));
    syncBoardNote(null, { topic: name, reason: "clear" });
  }
  // Closing preserves the topic draft and releases deferred board replacement.
  function closeTopicNotes() {
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.currentTarget();
    if (target && (target.kind === "topic" || target.kind === "panel")) popup.close("topic-notes");
    if (window.WsBoardNotes) window.WsBoardNotes.syncPills(region("board"));
  }
  function focusTopicNote(name) {
    if (window.wbPill && window.wbPill.apply && !window.wbPill.apply(function () { focusTopicNote(name); })) return;
    var topic = boardQ("section.topic[data-topic]").filter(function (el) { return el.getAttribute("data-topic") === name.replace(/#p[0-9]+$/, ""); })[0] || null;
    if (!topic) return;
    if (live && !tabShown("board")) setTab("board");
    if (window.WsCards && window.WsCards.activate) window.WsCards.activate(topic);
    if (window.WsCards && window.WsCards.unfoldTopic) window.WsCards.unfoldTopic(topic);
    var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(topic);
    if (card) anchor.select(card, { smooth: false });
    else topic.scrollIntoView({ block: "nearest", behavior: "instant" });
    if (window.BoardPopupComposer) ensureBoardPopup();
    var pen = boardNoteKey(name).indexOf("panel:") === 0 ? Array.from(topic.querySelectorAll("button.pfmention")).find(function (el) { return el.getAttribute("data-bpc-key") === boardNoteKey(name); }) : topic.querySelector(".tnote-toggle");
    if (pen) pen.click();
    else { topic.setAttribute("tabindex", "-1"); topic.focus({ preventScroll: true }); }
  }
  function parseTopicHash(h) {
    var raw = typeof h === "string" ? h : location.hash;
    if (raw.indexOf("#ws-topic=") !== 0) return "";
    try { return decodeURIComponent(raw.slice("#ws-topic=".length)).trim(); } catch (e) { return ""; }
  }
  function topicJumpFromHash(h) {
    var name = parseTopicHash(h !== undefined ? h : location.hash);
    if (!name) return false;
    focusTopicNote(name);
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
