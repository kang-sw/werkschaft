  // Shared by all rendered regions.
  var doc = document;
  function q(sel, root) { return Array.prototype.slice.call((root || doc).querySelectorAll(sel)); }
  var ta, hint, all;
  // replyEls looks the reply bar's controls up again: a dashboard board swap
  // can replace the bar while it keeps the topics, whose controls stay wired
  // to the run of this script that bound them.
  function replyEls() {
    ta = doc.getElementById("reply-text");
    hint = doc.getElementById("reply-hint");
    all = doc.getElementById("ack-all");
  }
  replyEls();

  // --- answer form -------------------------------------------------------
  // bind wires the controls under root; the page binds the whole document
  // once, and a served page binds the closed topics it fetches later
  // (window.wbBindBoard). A dashboard board swap runs this script again
  // over a document whose unchanged topics it kept, so each control is
  // marked when wired (once) and never wired twice.
  function once(el) {
    if (el.wbBound) return false;
    el.wbBound = true;
    return true;
  }
  // Item fields hold lead-authored HTML whose class attribute survives the
  // sanitizer, so every control here is selected by what a field cannot
  // carry: a data-* attribute, or an element the sanitizer drops (textarea,
  // button, label).
  function bind(root) {
    window.wbReplyItems = null;
    q(".card.policy[data-id]", root).forEach(function (card) {
      q(".opt[data-opt]", card).forEach(function (btn) {
        if (!once(btn)) return;
        function pick() {
          var on = btn.getAttribute("aria-pressed") === "true";
          q(".opt[data-opt]", card).forEach(function (b) { b.setAttribute("aria-pressed", "false"); });
          btn.setAttribute("aria-pressed", on ? "false" : "true");
          build();
        }
        // A link inside an option follows the link and picks nothing; a
        // summary inside one toggles its details and picks nothing.
        btn.addEventListener("click", function (e) { if (!e.target.closest("a, summary")) pick(); });
        // A stacked option card is a role="button" element, not a native
        // button, so it takes Enter and Space itself.
        if (btn.getAttribute("role") === "button") btn.addEventListener("keydown", function (e) {
          if (e.target !== btn || (e.key !== "Enter" && e.key !== " ")) return;
          e.preventDefault();
          pick();
        });
      });
    });
    // A check row answers one way at a time: its x stages "no" and clears
    // the box, opening the note for the reason; ticking the box stages "ok"
    // and releases the x.
    q(".ckrow[data-id] button.no-toggle", root).forEach(function (b) {
      if (once(b)) b.addEventListener("click", function () {
        var row = b.closest(".ckrow"), on = b.getAttribute("aria-pressed") !== "true";
        setNo(row, on);
        if (on) {
          var box = row.querySelector("label.ck > input");
          if (box) box.checked = false;
          openBoardNote(b);
        }
        build();
      });
    });
    q(".ckrow[data-id] label.ck > input", root).forEach(function (c) {
      if (once(c)) c.addEventListener("change", function () {
        if (c.checked) setNo(c.closest(".ckrow"), false);
        build();
      });
    });
    q("button.pfmention", root).forEach(function (pen) {
      var article = pen.closest(".wb-entry[data-panel]"), topic = pen.closest("section.topic[data-topic]");
      if (!article || !topic) return;
      var name = topic.getAttribute("data-topic"), id = article.getAttribute("data-panel");
      var key = "panel:" + name + ":" + id;
      pen.setAttribute("data-bpc-key", key);
      pen.setAttribute("data-bpc-title", "[" + name + "#" + id + "] " + (article.querySelector(".entry-recap").textContent || ""));
      var slot = article.querySelector("[data-panel-note-slot]");
      if (slot) slot.setAttribute("data-bpc-key", key);
    });
    q("button[data-bpc-trigger]", root).forEach(function (t) {
      if (t.classList.contains("no-toggle")) return;
      if (once(t)) t.addEventListener("click", function () { openBoardNote(t); });
    });
    q(".bpc-pill-slot[data-bpc-key]", root).forEach(function (slot) {
      if (once(slot)) slot.addEventListener("click", function (e) {
        var pill = e.target.closest(".bpc-pending-pill");
        if (pill) openBoardNote(pill);
      });
    });
    q("button[data-tbar-ask]", root).forEach(function (chip) {
      if (once(chip)) chip.addEventListener("click", function () { jumpToAsks(chip); });
    });
    q("label.ack > input", root).forEach(function (el) {
      if (!once(el)) return;
      el.addEventListener("input", function () { buildSoon(el); });
      el.addEventListener("change", build);
    });
    window.WsBoardNotes.syncPills(root);
    if (window.WsTopicReply) window.WsTopicReply.bind(root);
    var popup = window.BoardPopupComposer.shared();
    if (popup.isOpen()) popup.reanchor(root);
    inPageLinks(root);
  }
  // Status badges are navigation only; draft controls stay untouched.
  function jumpToAsks(chip) {
    var topic = chip.closest(".topic");
    if (topic) askJump(topic, chip.getAttribute("data-tbar-ask"), "instant");
  }
  // askJump lands on a topic's ask: want is an ask card itself, or the
  // state of the first ask to reach ("open", "ans", "held" or "ack"),
  // falling back to the stack when none is in that state. Header chips jump
  // instantly; the open-question bar (pill-pager.js) scrolls smoothly.
  function askJump(topic, want, behavior) {
    if (!topic) return;
    if (window.WsCards && window.WsCards.unfoldTopic) window.WsCards.unfoldTopic(topic);
    var asks = topic.querySelector("div.tbody.wb-asks");
    if (!asks) return;
    var target = want && want.nodeType === 1 ? (topic.contains(want) ? want : asks) : q(".card.policy[data-id], .ckrow[data-id]:not([data-assumed]), .arow[data-id]", asks).find(function (el) {
      var ack = el.classList.contains("arow");
      var box = el.querySelector("label.ack > input, label.ck > input");
      var note = itemNote(el);
      var answered = !!(el.querySelector('.opt[data-opt][aria-pressed="true"]') || (box && box.checked) ||
        el.hasAttribute("data-no") || note.trim() ||
        el.classList.contains("sent-sent") || el.classList.contains("sent-held"));
      var held = window.wbPill && window.wbPill.isHeld ? window.wbPill.isHeld(el) : el.classList.contains("wb-held");
      if (want === "ack") return ack && !answered;
      if (ack) return false;
      return want === "ans" ? answered : want === "held" ? held && !answered : !answered && !held;
    }) || asks;
    for (var p = target; p && p !== topic; p = p.parentElement) {
      if (p.tagName === "DETAILS") p.open = true;
      else if (p.classList && p.classList.contains("entry-panel") && window.wbPanel) window.wbPanel.setOpen(p, true);
    }
    var how = behavior === "smooth" ? "smooth" : "instant";
    if (window.wbHistory && window.wbHistory.navigate) window.wbHistory.navigate(target, { behavior: how });
    else if (target.scrollIntoView) target.scrollIntoView({ behavior: how, block: "start" });
    target.setAttribute("tabindex", "-1");
    target.focus({ preventScroll: true });
  }
  // setNo presses or releases a check row's x; the row carries data-no while
  // it stages "no".
  function setNo(row, on) {
    var b = row.querySelector("button.no-toggle");
    if (b) b.setAttribute("aria-pressed", on ? "true" : "false");
    if (on) row.setAttribute("data-no", ""); else row.removeAttribute("data-no");
    var key = "item:" + row.getAttribute("data-id"), kind = on ? "reject" : "check";
    var store = window.WsBoardNotes, entry = store.get(key);
    q(".bpc-pill-slot[data-bpc-key]", row).forEach(function (slot) { slot.setAttribute("data-bpc-kind", kind); });
    if (entry) {
      entry.kind = kind;
      entry.keepEmpty = true;
      store.set(key, entry);
    }
    var popup = window.BoardPopupComposer.shared(), target = popup.currentTarget();
    store.syncPills(doc);
    if (target && target.key === "item:" + row.getAttribute("data-id")) {
      popup.open({ key: target.key, kind: on ? "reject" : "check", title: checkTitle(on), preventFocus: true });
    }
  }
  function itemNote(row) {
    return window.WsBoardNotes.getText("item:" + row.getAttribute("data-id"));
  }
  function checkTitle(reject) {
    var key = reject ? "js.bpc.title.reject" : "js.bpc.title.check";
    var text = window.wsT ? window.wsT(key) : key;
    return text !== key ? text : reject ? "Rejection reason" : "Check note";
  }
  function noteTrigger(key) {
    return q("button[data-bpc-trigger]").find(function (el) {
      return el.getAttribute("data-bpc-key") === key && !el.classList.contains("no-toggle");
    });
  }
  function openBoardNote(trigger) {
    var key = typeof trigger === "string" ? trigger : trigger && trigger.getAttribute("data-bpc-key");
    var pen = noteTrigger(key);
    if (!pen) return;
    var row = pen.closest(".card, .arow, .ckrow, .srow");
    var topicEl = pen.closest("section.topic");
    var topic = topicEl ? topicEl.getAttribute("data-topic") : "";
    var itemId = row ? row.getAttribute("data-id") : "";
    var kind = pen.getAttribute("data-bpc-kind");
    // A live panel transfer replaces the pen while this popup stays open.
    var noteId = kind === "panel" ? pen.closest(".wb-entry").getAttribute("data-panel") : itemId;
    if (kind === "check") kind = row.hasAttribute("data-no") ? "reject" : "check";
    var store = window.WsBoardNotes, entry = store.get(key);
    function changed(state, discard) {
      if (discard) store.delete(key);
      else store.set(key, {
        kind: state.target.kind, topic: topic, id: noteId, text: state.text,
        voiceInput: state.voiceInput, capsules: state.capsules, mentions: state.commentMentions,
        keepEmpty: state.hasAttachments
      });
      store.syncPills(row || topicEl || pen);
      var owner = pen.isConnected === false ? (noteTrigger(key) || doc) : pen;
      owner.dispatchEvent(new CustomEvent("wb:note-change", {
        bubbles: true, detail: { key: key, topic: topic, itemId: itemId, reason: state.reason }
      }));
    }
    var popup = window.BoardPopupComposer.shared();
    popup.open({
      key: key, kind: kind, topic: topic, itemId: itemId,
      title: kind === "check" || kind === "reject" ? checkTitle(kind === "reject") : pen.getAttribute("data-bpc-title"),
      placeholder: pen.getAttribute("data-bpc-placeholder") || undefined,
      value: entry ? entry.text : "", capsules: entry ? entry.capsules : [],
      commentMentions: entry ? entry.mentions : [], voiceInput: !!(entry && entry.voiceInput),
      anchorEl: pen, anchorSelector: 'button[data-bpc-key=' + JSON.stringify(key) + ']:not(.no-toggle)',
      hasAttachments: function () {
        var text = popup.isOpen() && popup.currentTarget() && popup.currentTarget().key === key
          ? popup.getValue()
          : store.getText(key);
        return /\[Image #\d+\]/.test(text);
      },
      onInput: function (state) { changed(state, false); },
      onApply: function (state) { changed(state, false); },
      onClose: function (state) { changed(state, false); },
      onDiscard: function (state) { changed(state, true); }
    });
    return popup;
  }
  window.wbOpenBoardNote = openBoardNote;
  window.wbBuildReply = build;
  window.wbAskJump = askJump;
  // Keep one listener across board script reloads; it resolves current reply
  // controls and DOM owners rather than retaining a removed topic.
  if (!doc.wbNoteChangeBound) {
    doc.wbNoteChangeBound = true;
    doc.addEventListener("wb:note-change", function (e) {
      if (e.detail && e.detail.reason === "input" && e.target.closest) buildSoon(e.target);
      else build();
    });
  }

  // Size the standalone reply textarea to its content.
  // Skip hidden backing textareas owned by WsCapsules so typing does not force a layout flush.
  function grow(n) {
    if (n.classList && n.classList.contains("wsc-backing")) return;
    if (n.wbGrowPending) return;
    n.wbGrowPending = true;
    requestAnimationFrame(function () {
      n.wbGrowPending = false;
      if (n.isConnected === false) return;
      n.style.height = "auto";
      var height = n.scrollHeight;
      if (height) n.style.height = height + "px";
    });
  }
  // Bulk acknowledge: checks every ack row. Policy items stay manual.
  if (all && once(all)) all.addEventListener("change", function () {
    var on = this.checked;
    q("label.ack > input").forEach(function (c) { if (!heldAck(c)) c.checked = on; });
    build();
  });
  // Held ack rows are neither ticked (which would un-hold them) nor counted.
  // The box carries data-id itself, so the row lookup starts at its label.
  function heldAck(c) {
    var row = c.parentNode && c.parentNode.closest("[data-id]");
    return !!row && (window.wbPill && window.wbPill.isHeld ? window.wbPill.isHeld(row) : row.classList.contains("wb-held"));
  }
  function syncAll() {
    if (!all) return;
    var acks = (window.wbReplyAcks || []).filter(function (c) { return !heldAck(c); });
    var on = acks.filter(function (c) { return c.checked; }).length;
    var total = acks.length;
    all.checked = total > 0 && on === total;
    all.indeterminate = on > 0 && on < total;
  }

  // Typing builds the reply once a frame (buildSoon), not once a keystroke,
  // and re-marks the staged rows of the edited control's topic alone; a
  // click or change builds at once, for the whole board, and covers a build
  // still waiting. The waiting build lives on window, as this script runs
  // again on every dashboard board swap while the controls it bound keep
  // their run's functions. Anything that reads the reply (the copy button,
  // the dashboard's boardAnswers) flushes it first (flushBuild,
  // window.wbFlushReply).
  function buildSoon(el) {
    var p = window.wbBuildPending, topic = el.closest(".topic");
    if (p) {
      if (p.scope !== topic) p.all = true;
      return;
    }
    window.wbBuildPending = { scope: topic, all: !topic, frame: requestAnimationFrame(flushBuild), run: buildReply };
  }
  function flushBuild() {
    var p = window.wbBuildPending;
    if (!p) return;
    window.wbBuildPending = null;
    cancelAnimationFrame(p.frame);
    p.run(p.all ? null : p.scope);
  }
  window.wbFlushReply = flushBuild;
  function build() { buildReply(null); }

  // The reply is the answer block (answers.js) of the answered items, in
  // board order, and the topic notes. scope, when set, is the one topic
  // whose check rows' staged marks can have changed.
  function buildReply(scope) {
    var p = window.wbBuildPending;
    if (p) {
      window.wbBuildPending = null;
      cancelAnimationFrame(p.frame);
      scope = null;
    }
    replyEls();
    if (!ta) return;
    // Full builds establish board order; typing patches only the dirty topic.
    // Shared state survives script reloads whose existing controls retain handlers.
    if (!scope || !window.wbReplyItems) {
      scope = null;
      window.wbReplyItems = new Map();
      window.wbReplyAcks = q("label.ack > input");
    }
    q(".card.policy[data-id], .ckrow[data-id], .arow[data-id], .srow[data-id]", scope || doc).forEach(function (row) {
      var pick = row.querySelector('.opt[data-opt][aria-pressed="true"]');
      var box = row.querySelector("label.ack > input, label.ck > input");
      var answer = row.hasAttribute("data-no") ? "no" : pick ? pick.getAttribute("data-opt") : box && box.checked ? "ok" : "";
      var note = itemNote(row);
      if (row.classList.contains("ckrow") && (!scope || scope.contains(row))) row.classList.toggle("staged", !!(answer || note.trim()));
      window.wbReplyItems.set(row, { id: row.getAttribute("data-id"), answer: answer, note: note });
    });
    var text = window.wbAnswers.block(Array.from(window.wbReplyItems.values()), window.WsBoardNotes.topics());
    ta.value = text;
    // The block makes the reply several lines tall.
    ta.style.height = "";
    if (text.indexOf("\n") >= 0) grow(ta);
    hint.textContent = "";
    // A board with nothing to answer keeps its reply bar hidden until a topic
    // note gives it a line.
    var bar = ta.closest(".reply");
    if (bar.hasAttribute("data-idle")) bar.hidden = !text;
    syncAll();
  }

  // Copy: execCommand only; the async clipboard API is denied in sandboxed hosts.
  // When the command fails the reply stays selected for a manual copy.
  var copy = doc.getElementById("reply-copy");
  if (copy && once(copy)) copy.addEventListener("click", function () {
    flushBuild();
    replyEls();
    if (!ta.value) { hint.textContent = "∅"; return; }
    ta.focus(); ta.select();
    var ok = false;
    try { ok = doc.execCommand("copy"); } catch (e) { ok = false; }
    if (ok) {
      hint.innerHTML = '<svg class="i" aria-hidden="true"><use href="#i-check"/></svg>';
      ta.blur();
    } else {
      hint.textContent = "Ctrl+C";
    }
  });

  // The dashboard installs its own fragment router after the shared form.
  // Only a standalone document owns topic links here. Wait for load so
  // native fragment placement and the later stream script precede the jump.
  function bindTopicLinks(view) {
    if (!view || doc.wbTopicLinks || doc.body.classList.contains("dash")) return;
    doc.wbTopicLinks = true;
    function target() {
      var hash = view.location.hash;
      if (view.wbBoardJump || !/^#topic-(?:[0-9a-f]{2})+$/.test(hash)) return null;
      var node = doc.getElementById(hash.slice(1));
      return node && node.matches("section.topic[data-topic]") ? node : null;
    }
    function land() {
      var node = target();
      if (!node) return;
      if (node.matches('[data-wb-fold-owner="standalone"][data-size="fold"]')) {
        node.setAttribute("data-size", "base");
        node.querySelector(".tophead > .tbar > .topic-state").setAttribute("aria-expanded", "true");
      }
      view.wbHistory.navigate(node, { alignBottom: true, behavior: "instant" });
    }
    // Reload restores the outgoing entry before this script can intervene.
    // Decide at departure, including a hash cleared via replaceState.
    view.addEventListener("pagehide", function () {
      view.history.scrollRestoration = target() ? "manual" : "auto";
    });
    var initialHash = view.location.hash;
    function initial() {
      // The pager installs in-flow footers in its first write batch.
      view.wsWritePhase(function () {
        if (view.location.hash === initialHash) land();
      }, { owner: doc, key: "initial-topic" });
    }
    if (target()) {
      if (doc.readyState === "complete") Promise.resolve().then(initial);
      else view.addEventListener("load", initial, { once: true });
    }
    view.addEventListener("hashchange", function () {
      initialHash = null;
      land();
    });
    doc.addEventListener("click", function (e) {
      if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      var a = e.target.closest('a[href^="#topic-"]');
      if (!a || a.target || a.hasAttribute("download") || a.getAttribute("href") !== view.location.hash || !target()) return;
      // An already-current fragment click does not emit hashchange.
      e.preventDefault();
      land();
    });
  }
  bindTopicLinks(doc.defaultView);

  // --- in-page item links: open the collapsed blocks around the target ---
  function inPageLinks(root) {
    q('a[href^="#item-"], a[href^="#check-"], a[href^="#p"]', root).forEach(function (a) {
      if (once(a)) a.addEventListener("click", function (e) {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        // In the dashboard its document-level link handler (boardJump) owns
        // the click: it applies a buffered board update and unfolds the
        // destination topic before measuring. Consuming it here would land
        // on stale content or measure a folded panel.
        if (window.wbBoardJump) return;
        var id = a.getAttribute("href").slice(1);
        if (!/^(?:item-|check-|p)[1-9][0-9]*$/.test(id)) return;
        var history = window.wbHistory;
        if (!history || !history.navigate) return;
        var el = history.resolveTarget(id);
        if (!el) return;
        e.preventDefault();
        if (/^p[1-9]/.test(id) && history.loadTarget && history.loadTarget(doc, id)) return;
        for (var d = el.parentElement; d; d = d.parentElement) {
          if (d.tagName === "DETAILS") d.open = true;
          else if (d.classList && d.classList.contains("entry-panel") && window.wbPanel) window.wbPanel.setOpen(d, true);
        }
        history.navigate(el, { behavior: "instant" });
        el.classList.remove("flash"); void el.offsetWidth; el.classList.add("flash");
      });
    });
  }

  // --- class tag tooltips ----------------------------------------------
  // An item's class tag (policy / technical / announced) says what that
  // class asks of the reader in a native tooltip. The title is set on first
  // hover rather than rendered, so the text ships once in the client table
  // instead of on every row. One handler on the document covers tags a live
  // update or a board swap inserts later; the dashboard re-runs this script
  // on every board swap, so the handler attaches once.
  if (window.wsT && !window.wbTagTips) {
    window.wbTagTips = true;
    var tagKeys = { policy: "js.wb.tag.policy", technical: "js.wb.tag.technical", announced: "js.wb.tag.announced" };
    doc.addEventListener("mouseover", function (e) {
      var el = e.target;
      if (!el || !el.classList || !el.classList.contains("tag") || el.hasAttribute("title")) return;
      for (var c in tagKeys) if (el.classList.contains(c)) { el.setAttribute("title", wsT(tagKeys[c])); return; }
    });
  }

  bind(doc);
  window.wbBindBoard = bind;
  build();
