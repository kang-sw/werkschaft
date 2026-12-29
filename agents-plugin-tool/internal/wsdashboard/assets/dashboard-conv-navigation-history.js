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
    if (typeof paletteCancel === "function") paletteCancel();
    var epoch = ++effectJumpEpoch, seen = Object.create(null), waited = false, stubWaited = false, bodyAttempt = {}, bodyFailed = false;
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
      if (!loaded && window.wbHistory && window.wbHistory.navigate) window.wbHistory.navigate(target, { behavior: "instant", keep: lopts?.keep });
      else if (!loaded && cards && cards.activate) cards.activate(target);
      // loadTarget owns lazy-history positioning, including version folds.
      if (!target.closest(".wb-history")) {
        if (!loaded && (!window.wbHistory || !window.wbHistory.navigate)) {
          var anchor = window.WsBoardAnchor, card = anchor && anchor.owner && anchor.owner(target);
          if (card) anchor.select(card, { smooth: false, keep: lopts?.keep });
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
      var gate = window.wbPill && window.wbPill.beforeNavigate;
      if (gate) {
        var owner = !boardWide && window.wbPill.pending && $(topicID);
        var name = owner && inBoard(owner) && owner.getAttribute("data-topic");
        if (!gate(step, { topic: name, keep: lopts?.keep })) return;
        // The gate already tried the pending update. A second flush during
        // anchor selection could replace the target just before focus.
        lopts = { quiet: quiet, keep: true };
      }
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
        // An evicted body hydrates asynchronously through the stub queue.
        // Retry under this jump's epoch before declaring its entry absent.
        if (id !== topicID && topic.hasAttribute("data-wb-stub") && !bodyFailed && typeof boardStubWait === "function") {
          var bodyWait = boardStubWait(bodyAttempt);
          if (bodyWait) {
            bodyWait.then(function (n) {
              bodyFailed = !n;
              if (epoch === effectJumpEpoch) reveal();
            });
            return;
          }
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
    if (!link && conversationSelectionIntersects(card)) {
      console.warn("Board navigation skipped", "selection");
      return;
    }
    e.preventDefault();
    var row = t.closest("[data-wb-element]");
    if (row && card.contains && !card.contains(row)) row = null;
    var id = link ? link.getAttribute("data-wb-jump") : row ? row.getAttribute("data-wb-element") : card.getAttribute("data-wb-topic");
    effectJumpTo(card, id, link && link.hasAttribute("data-wb-quiet") ? { quiet: true, boardWide: true } : undefined);
  }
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
    if (e.type !== "keydown" && conversationSelectionIntersects(link)) {
      console.warn("Board navigation skipped", "selection");
      return;
    }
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
  // A navigation probe must not acquire the board's host-selection hold.
  function conversationSelectionIntersects(node) {
    var selection = window.getSelection && window.getSelection();
    if (!selection || selection.isCollapsed) return false;
    for (var i = 0; i < selection.rangeCount; i++) {
      var range = selection.getRangeAt(i);
      if (!range.collapsed && range.intersectsNode(node)) return true;
    }
    return false;
  }
  function pendingComposerNav(link, e) {
    var target = e && e.target;
    var chipsBar = typeof cchips !== "undefined" ? cchips : null;
    if (chipsBar && chipsBar.contains && chipsBar.contains(link)) {
      if (target && target.closest && target.closest(".unchip, [data-unchip], [data-untchip], [data-unmchip], [data-unselection], [data-unwpick], [data-unwcon], [data-unclose-request], [data-remove-action], [data-unvoice-input], input, textarea, select")) return "";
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

