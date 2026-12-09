  // Conversation cards navigate only this session's board and validated IDs.
  // The existing card/filter and history owners retain all geometry decisions.
  window.wsJumpToEntry = function (entryId) {
    if (!entryId) return false;
    var box = typeof entriesBox === "function" ? entriesBox() : $("convo");
    if (!box) return false;
    var esc = window.CSS && window.CSS.escape ? window.CSS.escape(String(entryId)) : String(entryId).replace(/["\\]/g, "\\$&");
    var el = box.querySelector('[data-entry="' + esc + '"], [data-entry-id="' + esc + '"], [id="' + esc + '"]');
    if (!el) return false;
    if (typeof live !== "undefined" && live && typeof tabShown === "function" && !tabShown("convo") && typeof setTab === "function") {
      setTab("convo");
    }
    try { el.scrollIntoView({ block: "center", behavior: "instant" }); } catch (e) { el.scrollIntoView(); }
    el.classList.remove("palette-flash");
    void el.offsetWidth;
    el.classList.add("palette-flash");
    setTimeout(function () { el.classList.remove("palette-flash"); }, 1600);
    return true;
  };
  var effectJumpEpoch = 0;
  function effectTopic(id) {
    if (typeof id !== "string" || !/^topic-(?:[0-9a-f]{2})+$/.test(id)) return null;
    return boardQ("section.topic[data-topic]").filter(function (n) { return n.id === id && inBoard(n); })[0] || null;
  }
  function effectJump(topicID, id, done, opts) {
    if (typeof topicID !== "string" || !/^topic-(?:[0-9a-f]{2})+$/.test(topicID) ||
        typeof id !== "string" || (id !== topicID && !/^(?:(?:item|check)-[1-9][0-9]{0,5}|[ep][1-9][0-9]*)$/.test(id))) return;
    var epoch = ++effectJumpEpoch, seen = Object.create(null), waited = false, stubWaited = false;
    // opts.quiet (a re: chip) keeps the board panel closed, as the board's own chip does.
    // opts.boardWide lets a re: chip land on a pinned panel version in another topic.
    var quiet = !!(opts && opts.quiet), boardWide = !!(opts && opts.boardWide), lopts = quiet ? { quiet: true } : undefined;
    if (doc.body.classList.contains("tk-paged") && tkApi) tkApi.leavePage();
    var cvc = window.WsCards && window.WsCards.convo, held = function (n) { return !!(cvc && cvc.holds(n)); };
    if (grid && !tabShown("board") && !(boardWide && typeof $ === "function" && held($(id)))) setTab("board");
    function result(topic, exact) { if (epoch === effectJumpEpoch && done) done(topic, exact); }
    function land(target, topic, loaded, exact) {
      var cards = window.WsCards, unfold = cards && cards.unfoldTopic;
      if (unfold) unfold(target);
      // A target on a docked page not shown (or, in the narrow view, on
      // the Main Board while a docked page shows) has its page shown first.
      // A paired reply card opens as a panel does, but never for its own
      // reply band (#eR), which shows while the card stays folded.
      for (var p = target; p && inBoard(p); p = p.parentNode) {
        if (p.tagName === "DETAILS" && !(quiet && p.matches(".entry-panel"))) p.open = true;
        else if (p.tagName === "DIV" && !quiet && p.classList.contains("entry-panel") && !target.closest(".wb-pair-reply")) window.wbPanel.setOpen(p, true);
      }
      if (!loaded && window.wbHistory && window.wbHistory.navigate) window.wbHistory.navigate(target, { behavior: "instant" });
      else if (!loaded && cards && cards.activate) cards.activate(target);
      // loadTarget owns lazy-history positioning, including version folds.
      if (!target.closest(".wb-history")) {
        if (!loaded && (!window.wbHistory || !window.wbHistory.navigate)) {
          var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(target);
          if (card) anchor.select(card, { smooth: false });
          if (target !== card) {
            target.scrollIntoView({ block: "start", behavior: "instant" });
            if (card && anchor.land) anchor.land(target);
          }
        }
        // Entry/item flashes belong to loadTarget; topic-only navigation
        // (including an absent element's fallback) uses the existing pulse.
        if (target === topic || !window.wbHistory || !window.wbHistory.loadTarget) {
          target.classList.remove("palette-flash");
          void target.offsetWidth;
          target.classList.add("palette-flash");
          setTimeout(function () { target.classList.remove("palette-flash"); }, 1600);
        }
      }
      if (!(opts && opts.preventFocus)) {
        target.setAttribute("tabindex", "-1");
        target.focus({ preventScroll: true });
      }
      result(true, exact);
    }
    function step() {
      if (epoch !== effectJumpEpoch) return;
      if (window.wbPill && window.wbPill.apply && !window.wbPill.apply(step)) return;
      var cards = window.WsCards, unfold = cards && cards.unfoldTopic;
      if (boardWide && id !== topicID) {
        var alternate = id.replace(/^(item|check)-/, function (s) { return s === "item-" ? "check-" : "item-"; });
        if (typeof virtualHydrateForTarget === "function") {
          virtualHydrateForTarget(id);
          if (alternate !== id) virtualHydrateForTarget(alternate);
        }
        var target = null;
        if (window.wbHistory && window.wbHistory.loadTarget) {
          boardBoxes().some(function (b) {
            target = window.wbHistory.loadTarget(b, id, unfold, false, lopts) || (alternate !== id && window.wbHistory.loadTarget(b, alternate, unfold, false, lopts));
            return !!target;
          });
          if (!target && typeof virtualHydrateLazyTopics === "function" && virtualHydrateLazyTopics()) {
            boardBoxes().some(function (b) {
              target = window.wbHistory.loadTarget(b, id, unfold, false, lopts) || (alternate !== id && window.wbHistory.loadTarget(b, alternate, unfold, false, lopts));
              return !!target;
            });
          }
        }
        var loaded = !!target && !!(window.wbHistory && window.wbHistory.loadTarget);
        if (!target || (target.id !== id && target.id !== alternate) || !inBoard(target) ||
            (/^(?:item|check)-/.test(id) && !target.matches(".card.policy[data-id], .arow[data-id], .ckrow[data-id], .srow"))) {
          target = null;
          loaded = false;
        }
        if (target) {
          var targetTopic = target.closest && target.closest("section.topic[data-topic]");
          if (targetTopic && targetTopic.hasAttribute && targetTopic.hasAttribute("data-state-filtered") && cards && cards.revealTopic) {
            cards.revealTopic(targetTopic, function () {
              if (epoch !== effectJumpEpoch) return;
              if (target.isConnected === false) { step(); return; }
              land(target, targetTopic, false, true);
            });
          } else land(target, targetTopic || target, loaded, true);
          return;
        }
        function fallbackTopic() {
          if (epoch !== effectJumpEpoch) return;
          var own = effectTopic(topicID);
          if (!own) { result(false, false); return; }
          var finishFallback = function () {
            if (epoch !== effectJumpEpoch) return;
            if (effectTopic(topicID) !== own) { fallbackTopic(); return; }
            land(own, own, false, false);
          };
          if (cards && cards.revealTopic) cards.revealTopic(own, finishFallback); else finishFallback();
        }
        function nextClosedOrFallback() {
          if (epoch !== effectJumpEpoch) return;
          var more = boardQ("button.closed-more[data-closed-next]")[0];
          var cursor = more && more.getAttribute("data-closed-next");
          if (more && !more.disabled && !seen[cursor]) {
            seen[cursor] = true;
            var pending = loadClosed(more);
            if (pending && pending.then) {
              pending.then(function (loadedMore) {
                if (epoch !== effectJumpEpoch) return;
                if (loadedMore) { waited = false; step(); }
                else fallbackTopic();
              });
              return;
            }
          }
          fallbackTopic();
        }
        var waiting = !waited && window.wbHistory && window.wbHistory.loading &&
          [window.wbHistory.loading(id), alternate !== id && window.wbHistory.loading(alternate)].filter(Boolean);
        if (waiting && waiting.length) {
          waited = true;
          Promise.all(waiting).then(function (results) {
            if (epoch !== effectJumpEpoch) return;
            if (results.some(Boolean)) step();
            else nextClosedOrFallback();
          });
          return;
        }
        var stubs = !stubWaited && typeof boardStubWait === "function" && boardStubWait();
        if (stubs) {
          stubWaited = true;
          stubs.then(function (n) {
            if (epoch !== effectJumpEpoch) return;
            if (n) step();
            else nextClosedOrFallback();
          });
          return;
        }
        nextClosedOrFallback();
        return;
      }
      var topic = effectTopic(topicID);
      if (!topic) {
        // Closed topics already have a paginated route. Do not invent a new
        // anchor/store API or search another session when a target is absent.
        var more = boardQ("button.closed-more[data-closed-next]")[0];
        var cursor = more && more.getAttribute("data-closed-next");
        if (!more || more.disabled || seen[cursor]) { result(false, false); return; }
        seen[cursor] = true;
        var pending = loadClosed(more);
        if (!pending || !pending.then) { result(false, false); return; }
        pending.then(function (loaded) { if (loaded) step(); else result(false, false); });
        return;
      }
      function reveal() {
        if (epoch !== effectJumpEpoch) return;
        // SSE may have replaced the topic while overview/filter restore ran.
        if (effectTopic(topicID) !== topic) { step(); return; }
        // Hydrate collapsed far topics before target lookup or lazy-gap loading
        // so stashed revisions, live rows, and inert history gaps exist in DOM.
        if (window.WsBoardAnchor && window.WsBoardAnchor.hydrate) {
          window.WsBoardAnchor.hydrate(topic, { immediate: true });
        }
        var target = topic, loaded = false;
        if (id !== topicID) {
          var alternate = id.replace(/^(item|check)-/, function (s) { return s === "item-" ? "check-" : "item-"; });
          if (window.wbHistory && window.wbHistory.loadTarget) target = window.wbHistory.loadTarget(topic, id, unfold, false, lopts) || (alternate !== id && window.wbHistory.loadTarget(topic, alternate, unfold, false, lopts));
          else target = /^item-/.test(id) ? topic.querySelector('[id="' + id + '"]') : null;
          loaded = !!target && !!(window.wbHistory && window.wbHistory.loadTarget);
          if (!target && alternate !== id) target = topic.querySelector('[id="' + alternate + '"]');
          if (!target || (target.id !== id && target.id !== alternate) || !inBoard(target) || target.closest("section.topic[data-topic]") !== topic ||
              (/^(?:item|check)-/.test(id) && !target.matches(".card.policy[data-id], .arow[data-id], .ckrow[data-id], .srow"))) target = null;
          if (!target) loaded = false;
          // A target in history the page has not fetched yet: decide once
          // its topic arrives.
          var waiting = !target && !waited && window.wbHistory && window.wbHistory.loading &&
            [window.wbHistory.loading(id), alternate !== id && window.wbHistory.loading(alternate)].filter(Boolean);
          if (waiting && waiting.length) { waited = true; Promise.all(waiting).then(reveal); return; }
        }
        var exact = !!target;
        if (!target) target = topic;
        land(target, topic, loaded, exact);
      }
      if (cards && cards.revealTopic) cards.revealTopic(topic, reveal); else reveal();
    }
    step();
  }
  function effectJumpTo(card, id, opts) {
    effectJump(card.getAttribute("data-wb-topic"), id, function (found, exact) {
      var status = card.querySelector(".wbupdate-status");
      if (status) status.textContent = !found ? wsT("js.whiteboard.jump.missing") : !exact ? wsT("js.whiteboard.jump.elementmissing") : "";
    }, opts);
  }
  function effectJumpClick(e) {
    var t = e.target, box = entriesBox();
    if (!t || !t.closest || !box || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    if (t.closest("[data-wb-nav]")) return;
    var card = t.closest(".wbupdate-topic[data-wb-topic]");
    if (!card || !box.contains(card)) return;
    var link = t.closest("a[data-wb-jump]");
    if (!link && t.closest("a, summary, button, input, textarea, select")) return;
    var selection = window.getSelection && window.getSelection();
    if (!link && selection && !selection.isCollapsed) return;
    e.preventDefault();
    var row = t.closest("[data-wb-element]");
    if (row && card.contains && !card.contains(row)) row = null;
    var id = link ? link.getAttribute("data-wb-jump") : row ? row.getAttribute("data-wb-element") : card.getAttribute("data-wb-topic");
    effectJumpTo(card, id, link && link.hasAttribute("data-wb-quiet") ? { quiet: true, boardWide: true } : undefined);
  }
  // The paired card's bar folds only the faded preview; the reply band stays.
  function pairToggleClick(e) {
    var t = e.target, box = entriesBox();
    var bar = t && t.closest && t.closest("button.wbupdate-pair-bar");
    var pair = bar && bar.closest(".wbupdate-pair");
    if (!pair || !box || !box.contains(pair) || e.button !== 0) return;
    e.preventDefault();
    var open = bar.getAttribute("aria-expanded") !== "true";
    var tok = typeof ConvoScroll === "object" ? ConvoScroll.captureAnchor() : null;
    bar.setAttribute("aria-expanded", open ? "true" : "false");
    pair.toggleAttribute("data-open", open);
    if (tok) ConvoScroll.restoreAnchor(tok, true);
  }
  doc.addEventListener("click", pairToggleClick);
  function effectJumpKey(e) {
    if ((e.key !== "Enter" && e.key !== " ") || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    var t = e.target, box = entriesBox();
    if (!t || !t.closest || !box) return;
    if (t.closest("[data-wb-nav], a, summary, button, input, textarea, select")) return;
    var row = t.closest(".wbupdate-row[data-wb-element]");
    var card = row && row.closest(".wbupdate-topic[data-wb-topic]");
    if (!row || !card || !box.contains(card)) return;
    e.preventDefault();
    effectJumpTo(card, row.getAttribute("data-wb-element"));
  }
  doc.addEventListener("click", effectJumpClick);
  doc.addEventListener("keydown", effectJumpKey);

  // User chips and references in committed previews share the card jump owner.
  // Delegation also covers held bubbles, subsequently paged conversation rows,
  // and pending composer capsules / fallback chips.
  function conversationBoardActivate(e) {
    var down = conversationBoardActivate._down;
    if (e.type === "click") conversationBoardActivate._down = null;
    if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey ||
        (e.type === "keydown" ? (e.key !== "Enter" && e.key !== " ") || e.repeat : e.button !== 0)) return;
    var link = e.target && e.target.closest && e.target.closest("[data-wb-nav]");
    if (!link) return;
    var box = entriesBox(), held = region("convlive"), pop = typeof icapsulePop !== "undefined" ? icapsulePop : null;
    var owned = inBoard(link) || (box && box.contains(link)) || (held && held.contains(link)) || (pop && pop.contains(link));
    var pendingKind = !owned ? pendingComposerNav(link, e) : "";
    if (!pendingKind && !owned) return;
    var selection = window.getSelection && window.getSelection();
    if (e.type !== "keydown" && selection && !selection.isCollapsed) return;
    if (pendingKind === "capsule" && down && typeof e.clientX === "number" && typeof e.clientY === "number" &&
        (Math.abs(e.clientX - down.x) > 5 || Math.abs(e.clientY - down.y) > 5)) return;
    e.preventDefault();
    var topic = link.getAttribute("data-wb-topic"), target = link.getAttribute("data-wb-nav");
    if (!topic) { toast(wsT("js.whiteboard.jump.itemmissing")); return; }
    if (typeof icapsuleClose === "function" && pop && pop.contains(link)) icapsuleClose(false);
    var tchipName = "";
    if (link.getAttribute) {
      tchipName = link.getAttribute("data-bpc-key") || link.getAttribute("data-tchip") || "";
      if (!tchipName && pendingKind === "capsule" && link.getAttribute("data-wsc-kind") === "topic-note") {
        try {
          var capPayload = JSON.parse(link.getAttribute("data-wsc-payload") || "{}");
          tchipName = (capPayload && capPayload.noteKey) || "";
        } catch (err) {}
        if (!tchipName) tchipName = link.getAttribute("data-wsc-key") || "";
      }
    }
    var keepSelectionFocus = pendingKind && isSelectionPendingNav(link);
    effectJump(topic, target, function (found, exact) {
      if (!found || !exact) { toast(wsT("js.whiteboard.jump.itemmissing")); return; }
      if (tchipName && typeof focusTopicNote === "function") focusTopicNote(tchipName);
    }, keepSelectionFocus ? { preventFocus: true } : undefined);
  }
  function pendingComposerNav(link, e) {
    var target = e && e.target;
    var chipsBar = typeof cchips !== "undefined" ? cchips : null;
    if (chipsBar && chipsBar.contains && chipsBar.contains(link)) {
      if (target && target.closest && target.closest(".unchip, [data-unchip], [data-untchip], [data-unmchip], [data-unselection], [data-unwpick], [data-unwcon], [data-unclose-request], [data-unvoice-input], input, textarea, select")) return "";
      return "chip";
    }
    var field = typeof ctext !== "undefined" ? ctext : null;
    var edit = field && field.wsc && field.wsc.editor ? field.wsc.editor : null;
    if (!edit || !edit.contains || !edit.contains(link)) return "";
    // Never hijack keystrokes in the editable composer surface.
    if (e && e.type === "keydown") return "";
    if (!link.matches || !link.matches(".wsc-capsule[data-wb-nav]")) return "";
    return "capsule";
  }
  function isSelectionPendingNav(link) {
    if (!link || !link.hasAttribute) return false;
    if (link.hasAttribute("data-selection-edit")) return true;
    if (link.getAttribute("data-wsc-kind") !== "mention") return false;
    var key = link.getAttribute("data-wsc-key");
    if (!key) return false;
    if (typeof bselections !== "undefined" && Array.isArray(bselections) && bselections.some(function (s) { return s.key === key; })) return true;
    try {
      var raw = link.getAttribute("data-wsc-payload");
      var parsed = raw ? JSON.parse(raw) : null;
      return !!(parsed && parsed.selectionKey);
    } catch (_) { return false; }
  }
  doc.addEventListener("mousedown", function (e) {
    conversationBoardActivate._down = e.button === 0 && typeof e.clientX === "number" && typeof e.clientY === "number" ? { x: e.clientX, y: e.clientY } : null;
  }, true);
  doc.addEventListener("click", conversationBoardActivate);
  doc.addEventListener("keydown", conversationBoardActivate);

  // --- chat block actions (msgacts, dashboard.tmpl) ---------------------------
  // Copy fetches the block's stored text from the entry text route
  // (entry_text_route.go) and copies it quietly: the button confirms
  // (data-done, with its pill pinned) for 1.6 s, so no toast doubles it. A
  // batch's bubbles share one entry key; the route answers one text per
  // bubble, in order, and the bubble's index picks its own. Where the async
  // Clipboard API takes a pending item, the write starts inside the click,
  // so a browser that ties clipboard writes to the gesture still allows it
  // after the fetch; elsewhere the fetched text goes through copyText. A
  // disabled action (rewind, edit) only shows its tooltip.
  var ACT_CONFIRM_MS = 1600;
  function entryText(msg) {
    // A folded reply lives under the turn's entry, but Copy uses the reply key.
    var clone = msg.closest("[data-wb-clone-entry]");
    var holder = clone || msg.closest("[data-entry]");
    var key = holder && holder.getAttribute(clone ? "data-wb-clone-entry" : "data-entry");
    if (!key || !window.fetch) return Promise.reject(new Error("no entry"));
    var index = 0;
    if (holder !== msg) {
      var selector = holder.matches(".reply-batch") ? ".msg.fromlead" : ".msg.user";
      var bubbles = Array.prototype.filter.call(holder.children, function (child) { return child.matches(selector); });
      index = bubbles.indexOf(msg);
    }
    return fetch("/s/" + rid + "/entry?key=" + encodeURIComponent(key), { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      var text = ans && ans.blocks && ans.blocks[index];
      if (typeof text !== "string") throw new Error("no text");
      return text;
    });
  }
  function copyEntry(msg) {
    var text = entryText(msg);
    function viaCopyText() { return text.then(function (s) { return copyText(s, true); }); }
    if (window.ClipboardItem && window.isSecureContext && navigator.clipboard && navigator.clipboard.write) {
      var item = null;
      try { item = new ClipboardItem({ "text/plain": text.then(function (s) { return new Blob([s], { type: "text/plain" }); }) }); } catch (e) { item = null; }
      if (item) return navigator.clipboard.write([item]).then(function () { return true; }, viaCopyText);
    }
    return viaCopyText();
  }
  // actConfirm shows b's tooltip (a disabled action), or its done state with
  // its pill pinned (a copy), for ACT_CONFIRM_MS.
  function actConfirm(b, done) {
    var bar = b.parentNode;
    clearTimeout(b.wsActTimer);
    b.setAttribute(done ? "data-done" : "data-tipshow", "");
    if (done) bar.setAttribute("data-pinned", "");
    b.wsActTimer = setTimeout(function () {
      b.removeAttribute("data-done");
      b.removeAttribute("data-tipshow");
      bar.removeAttribute("data-pinned");
    }, ACT_CONFIRM_MS);
  }
  function msgActClick(e) {
    var t = e.target, box = entriesBox();
    var b = t && t.closest ? t.closest(".d-act") : null;
    if (!b || !box || !box.contains(b)) return;
    e.preventDefault();
    if (b.getAttribute("aria-disabled") === "true") { actConfirm(b, false); return; }
    if (b.getAttribute("data-act") !== "copy" || b.wsActBusy) return;
    b.wsActBusy = true;
    copyEntry(b.closest(".msg")).then(function (ok) {
      b.wsActBusy = false;
      if (!ok) throw new Error("copy refused");
      actConfirm(b, true);
    }).catch(function () {
      b.wsActBusy = false;
      toast(wsT("js.entry.copyfail"));
    });
  }
  doc.addEventListener("click", msgActClick);

  // --- older history: loaded a page at a time when scrolled to the top -------
  // The region draws the newest entries; older ones come from the history
  // route and are prepended with the scroll position kept. histBefore is the
  // next page's cursor ("" asks for the newest page, so a page that drew no
  // entries can still start loading); null takes it from the box's oldest
  // entry. histReset forgets the cursor and the end once the box's oldest
  // entry changed under it (evicted, or the box started over), and its epoch
  // drops a page still in flight, which would no longer join what the box
  // holds.
  var histBefore = null, histEnd = false, histBusy = false, histEpoch = 0, histPromise = null;
  function histReset() {
    var s = liveCallStore(); s.map = Object.create(null); s.order = [];
    histBefore = null; histEnd = false; histBusy = false; histPromise = null; histEpoch++; emitAuditEvent("ws-history-reset", {});
  }
  function fetchHistoryPage(opts) {
    opts = opts || {};
    if (histEnd || !window.fetch || !convo || (!opts.force && !visible(convo))) return Promise.resolve({ end: !!histEnd, skipped: true });
    if (histBusy) return histPromise || Promise.resolve({ end: !!histEnd, skipped: true });
    var box = entriesBox();
    if (!box) return Promise.resolve({ end: true, skipped: true });
    var prevOldest = firstEntryEl(box), prevOldestAt = prevOldest ? prevOldest.getAttribute("data-at") || "" : "";
    if (histBefore === null) {
      histBefore = prevOldest ? prevOldest.getAttribute("data-entry") || "" : "";
    }
    histBusy = true;
    var epoch = histEpoch;
    var url = "/s/" + rid + "/history?n=50" + (histBefore ? "&before=" + encodeURIComponent(histBefore) : "");
    var p = fetch(url, { credentials: "same-origin", cache: "no-store" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (res) {
      if (epoch !== histEpoch) return { aborted: true, end: !!histEnd };
      histBusy = false;
      histPromise = null;
      // Keep what the user was reading in place: the prepended height goes
      // above the reading anchor, which the controller moves back under it.
      var mergeTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("history", "conv-history:merge", true) : null;
      var tok = ConvoScroll.captureAnchor(), added;
      try {
        added = mergeEntries(box, frag(res.html || ""));
        added.forEach(sweepOutImgs);
        ConvoScroll.restoreAnchor(tok, true);
      } finally { if (mergeTok) WsJank.end(mergeTok, { count: added ? added.length : 0, generation: epoch }); }
      // Capture the reader's current anchor at each pass, not the pre-fetch
      // anchor: the user may have scrolled while these tasks waited.
      var current = sessionCurrent();
      function enhance(op, fn) {
        setTimeout(function () {
          var stale = epoch !== histEpoch || !current() || box.isConnected === false;
          var stageTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("history", op, true) : null;
          try {
            if (stale) return;
            var anchor = ConvoScroll.captureAnchor();
            try { fn(added.filter(function (node) { return node.isConnected !== false; })); }
            finally { ConvoScroll.restoreAnchor(anchor, true); }
          } finally { if (stageTok) WsJank.end(stageTok, { count: added.length, generation: epoch, deferred: true, cancelled: stale }); }
        }, 0);
      }
      enhance("conv-history:mermaid", mermaid);
      enhance("conv-history:math", math);
      if (res.before) histBefore = res.before;
      if (res.end || !res.before) histEnd = true;
      var nextOldest = firstEntryEl(box), nextOldestAt = nextOldest ? nextOldest.getAttribute("data-at") || "" : "";
      emitAuditEvent("ws-history-page", { prevOldestAt: prevOldestAt, oldestAt: nextOldestAt, end: !!histEnd, empty: !nextOldest });
      // Next frame's read phase: a read now would force the merge's layout.
      if (!opts.skipNearTop) wsReadPhase(nearTop);
      return { added: added, end: !!histEnd };
    }, function () {
      // A failed fetch (daemon replaced, network) is retried on the next
      // scroll to the top, after a pause.
      if (epoch === histEpoch) {
        histPromise = null;
        setTimeout(function () { if (epoch === histEpoch) histBusy = false; }, 3000);
      }
      return { error: true, end: !!histEnd };
    });
    histPromise = p;
    return p;
  }
  function loadHistory() { fetchHistoryPage(); }
  // nearTop loads older entries when the conversation is scrolled to (or
  // too short to scroll away from) its top.
  function nearTop() {
    // A swap's boot reads in the read phase (dashboard-layout-phase.js).
    if (typeof swapBoot !== "undefined" && swapBoot) {
      wsReadPhase(function () {
        var needs = convo && visible(convo) && ConvoScroll.plannedTop() < 160;
        // Visibility was measured above; the fetch must not measure it again after boot writes.
        wsWritePhase(function () { if (needs) fetchHistoryPage({ force: true }); });
      });
      return;
    }
    if (convo && visible(convo) && convo.scrollTop < 160) loadHistory();
  }
  if (convo) convo.addEventListener("scroll", nearTop);

  // --- #entry=<key> jump: paginate up to 5 pages, highlight, or show notice --
  var ENTRY_JUMP_MAX_PAGES = 5, ENTRY_FLASH_MS = 1800, ENTRY_NOTICE_MS = 4500;
  // entryJumpDone is the key already scrolled to: the shell replays a cached
  // frame's unchanged #entry= hash on every return, and that is not a request.
  var entryJumpEpoch = 0, entryJumpPending = "", entryJumpDone = "", entryNoticeEl = null, entryNoticeTimer = 0;
  // A session swap (resetSession) starts the history over, as a load does:
  // the old session's cursor and end are forgotten, a page or jump in
  // flight for it is dropped (the epochs), and its notice goes.
  if (typeof onSessionReset === "function") onSessionReset(function () {
    histReset();
    entryJumpEpoch++; entryJumpPending = entryJumpDone = "";
    clearTimeout(entryNoticeTimer); entryNoticeTimer = 0;
    if (entryNoticeEl && entryNoticeEl.parentNode) entryNoticeEl.parentNode.remove();
    entryNoticeEl = null;
  });
  function parseEntryHash(h) {
    var raw = String(h || "");
    if (raw.charAt(0) === "#") raw = raw.slice(1);
    var m = /(?:^|&)entry=([^&]+)/.exec(raw);
    if (!m) return "";
    try { return decodeURIComponent(m[1]).trim(); } catch (_) { return m[1].trim(); }
  }
  function entryJumpNotice(text) {
    if (!convo) return;
    if (!entryNoticeEl || !entryNoticeEl.isConnected) {
      var wrap = doc.createElement("div");
      wrap.className = "conv-entry-notice-wrap";
      var pill = doc.createElement("div");
      pill.className = "conv-entry-notice";
      pill.setAttribute("role", "status");
      pill.setAttribute("aria-live", "polite");
      pill.hidden = true;
      wrap.appendChild(pill);
      convo.insertBefore(wrap, convo.firstChild);
      entryNoticeEl = pill;
    }
    entryNoticeEl.textContent = text;
    entryNoticeEl.hidden = false;
    if (entryNoticeTimer) clearTimeout(entryNoticeTimer);
    entryNoticeTimer = setTimeout(function () {
      entryNoticeTimer = 0;
      if (entryNoticeEl) entryNoticeEl.hidden = true;
    }, ENTRY_NOTICE_MS);
  }
  function entryJumpRevealTarget(box, el, key) {
    var target = el;
    if (el.getAttribute && el.getAttribute("data-wb-folded") === "1") {
      var turns = box.querySelectorAll("[data-conv-turn][data-replies]");
      for (var i = 0; i < turns.length; i++) {
        var ids = (turns[i].getAttribute("data-replies") || "").split(" ");
        var idx = ids.indexOf(key);
        if (idx >= 0) {
          turns[i].open = true;
          var clones = turns[i].querySelectorAll("[data-wb-clone]");
          var exact = null;
          for (var c = 0; c < clones.length; c++) {
            if (clones[c].getAttribute && clones[c].getAttribute("data-wb-clone-entry") === key) { exact = clones[c]; break; }
          }
          target = exact || clones[idx] || clones[0] || turns[i];
          break;
        }
      }
    }
    // A row inside a whiteboard-only cluster is hidden until its cluster opens.
    if (typeof wbRevealClustered === "function") wbRevealClustered(box, target);
    for (var p = target; p && p !== box; p = p.parentNode) {
      if (p.tagName === "DETAILS") p.open = true;
    }
    return target;
  }
  function entryJumpFlash(target) {
    if (!target || !target.classList) return;
    target.classList.remove("conv-entry-flash");
    void target.offsetWidth;
    target.classList.add("conv-entry-flash");
    clearTimeout(target.wsEntryFlashTimer);
    target.wsEntryFlashTimer = setTimeout(function () {
      target.classList.remove("conv-entry-flash");
    }, ENTRY_FLASH_MS);
  }
  // opts.instant: land at once (a deferred or replayed jump is a restore).
  function entryJumpTo(key, opts) {
    if (!key || !convo) return Promise.resolve(false);
    if (typeof shHidden !== "undefined" && shHidden) {
      entryJumpPending = key;
      return Promise.resolve(false);
    }
    entryJumpPending = "";
    if (grid && typeof tabShown === "function" && !tabShown("convo")) {
      if (typeof setTab === "function") setTab("convo");
      if (typeof setCtab === "function") setCtab("convo");
    }
    var epoch = ++entryJumpEpoch;
    var pages = 0;
    function finishFound(box, el) {
      if (epoch !== entryJumpEpoch) return false;
      // Flush any pending async whiteboard-only fold before revealing/flashing
      // so newly paginated replies are already cloned into their turn drawer.
      if (typeof wbOnlyOn === "function" && wbOnlyOn() && typeof wbFoldSync === "function") wbFoldSync();
      var target = entryJumpRevealTarget(box, el, key);
      if (ConvoScroll.jump(target, opts && opts.instant ? { instant: true } : undefined) !== false) entryJumpDone = key;
      entryJumpFlash(target);
      return true;
    }
    function step() {
      if (epoch !== entryJumpEpoch) return Promise.resolve(false);
      var box = entriesBox();
      if (!box) return Promise.resolve(false);
      var hit = entryKeys(box)[key];
      if (hit) return Promise.resolve(finishFound(box, hit));
      if (histEnd || pages >= ENTRY_JUMP_MAX_PAGES || !window.fetch) {
        entryJumpNotice(wsT("js.conv.entry.not_found"));
        return Promise.resolve(false);
      }
      var wait = histBusy && histPromise ? histPromise : null;
      if (wait) {
        return wait.then(function () { return step(); });
      }
      pages++;
      return fetchHistoryPage({ force: true, skipNearTop: true }).then(function (res) {
        if (epoch !== entryJumpEpoch) return false;
        if (res && (res.aborted || res.error || res.skipped)) {
          entryJumpNotice(wsT("js.conv.entry.not_found"));
          return false;
        }
        return step();
      });
    }
    return step();
  }
  // opts.replay: the shell re-applying a cached frame's hash on return; an
  // already-scrolled key is skipped, a new one lands instantly.
  function entryJumpFromHash(h, opts) {
    var key = parseEntryHash(h !== undefined ? h : location.hash);
    if (!key) { entryJumpDone = ""; return Promise.resolve(false); }
    if (opts && opts.replay) return key === entryJumpDone ? Promise.resolve(false) : entryJumpTo(key, { instant: true });
    return entryJumpTo(key);
  }
  function entryJumpRunPending() {
    if (!entryJumpPending) return;
    var key = entryJumpPending;
    entryJumpPending = "";
    entryJumpTo(key, { instant: true });
  }
  if (typeof window !== "undefined") {
    window.wsEntryJumpFromHash = entryJumpFromHash;
    window.addEventListener("hashchange", function () { entryJumpFromHash(); });
  }

  // --- chat jump arrow (top-left of #convo) --------------------------------
  // Single arrow that jumps to the user's most recent own message not
  // currently visible in #convo; points up when above, down when below, and
  // hides when the latest own message is already visible (or none exist).
  function userJumpTarget(msgs, viewTop, viewBottom) {
    var latest = null, rect = null;
    for (var i = msgs.length - 1; i >= 0; i--) {
      var r = msgs[i].getBoundingClientRect();
      if (!r || (!r.width && !r.height)) continue;
      latest = msgs[i];
      rect = r;
      break;
    }
    if (!latest) return null;
    if (rect.bottom > viewTop && rect.top < viewBottom) return null;
    return { el: latest, dir: rect.bottom <= viewTop ? "up" : "down" };
  }
  var userJumpBtn = null, userJumpCur = null, userJumpFrame = 0;
  function ensureUserJump() {
    if (!convo) return null;
    if (userJumpBtn && userJumpBtn.isConnected) return userJumpBtn;
    var wrap = doc.createElement("div");
    wrap.className = "d-jump-wrap";
    var btn = doc.createElement("button");
    btn.type = "button";
    btn.className = "d-jump-btn";
    btn.hidden = true;
    btn.innerHTML = '<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M5 12l7-7 7 7"/></svg>';
    btn.addEventListener("click", function () {
      if (!userJumpCur || !userJumpCur.el || userJumpCur.el.isConnected === false) return;
      ConvoScroll.jump(userJumpCur.el);
    });
    wrap.appendChild(btn);
    convo.insertBefore(wrap, convo.firstChild);
    userJumpBtn = btn;
    return btn;
  }
  function updateUserJump() {
    userJumpFrame = 0;
    var btn = ensureUserJump();
    if (!btn) return;
    var shown = visible(convo), hit = null;
    if (shown) {
      var cr = convo.getBoundingClientRect();
      hit = userJumpTarget(convo.querySelectorAll(".msg.user"), cr.top, cr.bottom);
    }
    var current = sessionCurrent();
    wsWritePhase(function () {
      if (!current() || btn !== userJumpBtn) return;
      userJumpCur = hit;
      var hide = !hit;
      if (btn.hidden !== hide) btn.hidden = hide;
      if (!hit) return;
      if (btn.getAttribute("data-dir") !== hit.dir) btn.setAttribute("data-dir", hit.dir);
      var tip = hit.dir === "down" ? wsT("js.convo.jump.down") : wsT("js.convo.jump.up");
      if (btn.title !== tip) btn.title = tip;
      if (btn.getAttribute("aria-label") !== tip) btn.setAttribute("aria-label", tip);
    });
  }
  function scheduleUserJump() {
    if (!convo || userJumpFrame) return;
    // Create the button before its first visibility read.
    ensureUserJump();
    userJumpFrame = -1;
    wsReadPhase(updateUserJump);
  }
  function resetUserJump() {
    // The phase reset drops this session's queued read before it can clear
    // the dedup flag. Let the next session schedule its own measurement.
    userJumpFrame = 0;
  }
  onSessionReset(resetUserJump);
  if (convo) {
    convo.addEventListener("scroll", scheduleUserJump, { passive: true });
    window.addEventListener("resize", scheduleUserJump);
    // Layout changes arrive from the observer; a mutation only matters when it
    // adds or removes a user message (streaming text nodes do not), so the
    // rect reads of updateUserJump run once per layout or scroll, not per patch.
    ConvoScroll.watch(scheduleUserJump);
    if (window.MutationObserver) {
      var touchesUser = function (n) { return n.nodeType === 1 && (n.matches(".msg.user") || !!n.querySelector(".msg.user")); };
      new MutationObserver(function (recs) {
        if (recs.some(function (r) {
          var n = r.target;
          if (n && n.closest && n.closest(".d-jump-wrap")) return false;
          return Array.prototype.some.call(r.addedNodes, touchesUser) || Array.prototype.some.call(r.removedNodes, touchesUser);
        })) scheduleUserJump();
      }).observe(convo, { childList: true, subtree: true });
    }
    scheduleUserJump();
  }

  // mermaid draws every undrawn mermaid block, loading the shared script
  // once; a call while it loads is covered by the draw its onload runs, and
  // a failed load (daemon restarting) is retried by the next call. roots
  // (an element or a list of them: what a swap just inserted) limits the
  // look for undrawn blocks to them; omitted, the whole page is looked at.
  var mermaidLoading = false, mermaidPending = new WeakSet(), mermaidAdmitted = new WeakSet();
  function mermaidDraw(pre) {
    mermaidPending.delete(pre);
    if (!pre.isConnected) return;
    mermaidAdmitted.add(pre);
    if (window.mermaid) { window.wbMermaid(); return; }
    if (mermaidLoading) return;
    mermaidLoading = true;
    var s = doc.createElement("script");
    s.src = window.wbMermaidFile;
    s.onload = function () {
      mermaidLoading = false;
      window.wbMermaid();
    };
    s.onerror = function () { mermaidLoading = false; s.remove(); };
    doc.head.appendChild(s);
  }
  // The renderer consults this for both its scan and async completions.
  window.wbMermaidAllowed = function (pre) {
    if (pre.hasAttribute("data-processed")) {
      mermaidAdmitted.add(pre);
    } else if (!mermaidAdmitted.has(pre)) {
      mermaid(pre);
      return false;
    }
    if (afterPaintPaused()) {
      if (!mermaidPending.has(pre)) {
        mermaidPending.add(pre);
        sessionAfterPaint(function () { mermaidDraw(pre); });
      }
      return false;
    }
    return true;
  };
  function mermaid(roots) {
    var list = roots == null ? [doc] : Array.isArray(roots) ? roots : [roots];
    if (!window.wbMermaidFile) return;
    list.forEach(function (r) {
      var nodes = r.matches && r.matches("pre.mermaid") ? (r.hasAttribute("data-processed") ? [] : [r]) : q("pre.mermaid:not([data-processed])", r);
      nodes.forEach(function (pre) {
        if (pre.hasAttribute("data-processed") || mermaidPending.has(pre)) return;
        mermaidPending.add(pre);
        var current = sessionCurrent();
        sessionAfterPaint(function () {
          if (!pre.isConnected || pre.hasAttribute("data-processed")) return;
          var watch = window.wbHistory && window.wbHistory.watch;
          if (!watch || !window.IntersectionObserver) { mermaidDraw(pre); return; }
          var handle, unwatched = false, disposeWatch = null;
          function unwatch() {
            if (!handle) return;
            var h = handle;
            handle = null;
            h.unwatch();
          }
          handle = watch(pre, { margin: "800px", onChange: function (report) {
            if (unwatched || !current() || !report.visible) return;
            unwatched = true;
            if (disposeWatch) {
              if (typeof sessionUnscope === "function") sessionUnscope(disposeWatch);
              disposeWatch();
            } else {
              unwatch();
            }
            if (pre.hasAttribute("data-processed")) return;
            if (!pre.hasAttribute("data-wb-src")) pre.setAttribute("data-wb-src", pre.textContent);
            if (!pre.hasAttribute("data-loading")) {
              pre.setAttribute("data-loading", "");
              pre.style.minHeight = Math.max(0, report.rect && report.rect.height || 0) + "px";
              var spinner = doc.createElement("span");
              spinner.className = "spin"; spinner.setAttribute("aria-hidden", "true");
              pre.replaceChildren(spinner);
            }
            sessionAfterPaint(function () { mermaidDraw(pre); });
          } });
          if (unwatched) unwatch();
          else if (handle) disposeWatch = sessionScoped(unwatch);
        });
      });
    });
  }
  onSessionReset(function () {
    mermaidPending = new WeakSet(); mermaidAdmitted = new WeakSet();
  });

  // math renders every unrendered .ws-math placeholder into native MathML via
  // vendored KaTeX, loading the shared script once on demand. A call while it
  // loads is covered by the onload pass, and a failed load resets so a later
  // call retries. Pages without unrendered math nodes incur zero script fetch.
  var mathLoading = false;
  function math(roots) {
    var list = roots == null ? [doc] : Array.isArray(roots) ? roots : [roots];
    if (!window.wbKatexFile || !list.some(function (r) {
      return !!r && ((r.nodeType === 1 && r.matches && r.matches(".ws-math:not([data-math-rendered])")) ||
        (r.querySelector && !!r.querySelector(".ws-math:not([data-math-rendered])")));
    })) return;
    if (window.katex) {
      if (window.WsMath && typeof window.WsMath.render === "function") {
        list.forEach(function (r) { if (r) window.WsMath.render(r); });
      } else if (typeof window.wbMath === "function") {
        window.wbMath();
      }
      return;
    }
    if (mathLoading) return;
    mathLoading = true;
    var s = doc.createElement("script");
    s.src = window.wbKatexFile;
    s.onload = function () {
      mathLoading = false;
      if (typeof window.wbMath === "function") window.wbMath();
      else if (window.WsMath && typeof window.WsMath.render === "function") window.WsMath.render(doc);
    };
    s.onerror = function () { mathLoading = false; if (s.parentNode) s.parentNode.removeChild(s); };
    doc.head.appendChild(s);
  }

  // --- closed topics past the board cap: dashboard-conv-closed.js -----------
