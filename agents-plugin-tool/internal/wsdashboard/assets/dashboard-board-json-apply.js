  function boardJsonReorder(el, order) {
    var cards = window.WsCards;
    if (!cards) return false;
    var slots = boardJsonModule.boardOrderSlots(el, order, cards.docked(), cards.toolbar());
    if (!slots) return false;
    var overview = window.WsOverview;
    var live = overview && overview.previewNode ? overview.previewNode() : null;
    var placeholder = overview && overview.placeholderNode ? overview.placeholderNode() : null;
    var liveIndex = live && placeholder && live.isConnected && placeholder.isConnected ? slots.indexOf(placeholder) : -1;
    if (liveIndex >= 0) slots[liveIndex] = live;
    var plan = cards.weave(slots, true);
    if (liveIndex >= 0 && live && placeholder && placeholder.isConnected) {
      var planIndex = plan.board.indexOf(live);
      if (planIndex >= 0) {
        var duplicate = plan.board.indexOf(placeholder);
        if (duplicate >= 0 && duplicate !== planIndex) {
          plan.board.splice(duplicate, 1);
          if (duplicate < planIndex) planIndex--;
        }
        plan.board[planIndex] = placeholder;
      }
    }
    cards.settle(el, plan, true);
    anchorRelayout(false);
    return true;
  }
  // Compare the last offered canonical revision, not the partially displayed
  // projection. Held leaves and their retries must never replay an arrival.
  function boardJsonUpdate(hash, input) {
    var latest = boardLatest && boardLatest.html;
    var update = { layout: false, arrivals: 0 };
    if (!input.projections || !latest?.projections || boardLatest.hash === hash) return update;
    update.layout = boardJsonOrderDirty && (latest.order.length !== input.order.length ||
      input.order.some(function (name, i) { return latest.order[i] !== name; }));
    var live = !input.snapshot && boardMotionLive?.deref() === input;
    boardJsonDirty.forEach(function (name) {
      var next = input.projections[name];
      if (!next) return;
      var facts = boardJsonModule.boardUpdateFacts(latest.projections[name], next,
        !live || update.arrivals || (update.edits && !update.motion) ? undefined : function (key, id) {
          boardMotionOffer(update, name, key, id, "modified");
        });
      if (facts.layout) update.layout = true;
      if (!input.snapshot && facts.arrivals.length) {
        update.arrivals += facts.arrivals.length;
        if (live && update.arrivals === 1) {
          var id = facts.arrivals[0];
          boardMotionOffer(update, name, next.entries[id].node, id, "entry");
        }
      }
    });
    return update;
  }
  function boardJsonPrepare(hash, input, still) {
    if (boardJsonLegacyApply || !boardJsonActive || !input || !input.boardJson) return null;
    if (input !== boardJsonInput) { boardJsonStats.slowReasons.coalesced++; return function () { return "coalesced"; }; }
    var el = region("board"), fallback = false;
    // A matching first snapshot adopts SSR without parsing or patching any topic.
    var allMatch = !input.forced && input.initial && input.order.every(function (name) {
      var section = boardJsonSection(name);
      return section && section.getAttribute("data-th") === input.hashes[name];
    });
    if (input.initial && allMatch) { boardJsonSlow = false; boardJsonAppliedShell = input.shellHTML; boardJsonAdoptAll(); }
    if (boardJsonSlow) { boardJsonStats.slow++; return null; }
    var change = boardJsonUpdate(hash, input);
    var token = change.layout ? BoardScroll.beginUpdate("board") : null;
    var done = false;
    function finish() {
      if (done) return;
      done = true;
      if (token) BoardScroll.commitUpdate(token);
    }
    function apply() {
      if (done) return;
      try {
        if (input !== boardJsonInput || (token && token.gen !== BoardScroll.generation())) {
          boardJsonStats.slowReasons.coalesced++;
          return input !== boardJsonInput ? "coalesced" : "generation";
        }
        var fresh = !boardLatest || boardLatest.hash !== hash;
        var result = patch();
        if (fallback && result !== true) return result;
        if (token) {
          token.arrivals = fresh ? change.arrivals : 0;
          if (still) token.follow = false;
        }
      } finally { finish(); boardMotionPrune(); }
      if (fresh && !still && !input.snapshot) boardMotionPlay(change, input);
      return true;
    }
    apply.dispose = finish;
    return apply;

    function patch() {
      var previous = boardRendered, latest = boardLatest, unpatched = Object.create(null);
      var reorder = boardJsonOrderDirty && previous && previous.order &&
        (previous.order.length !== input.order.length || input.order.some(function (key, i) { return previous.order[i] !== key; }));
      var mutations = 0, insertedTotal = 0, shellChanged = boardJsonAppliedShell !== input.shellHTML;
      var anyHistoryChanged = false, anyItemsChanged = false;
      boardOffered = !boardLatest || boardLatest.hash !== hash ? { hash: hash, previous: boardLatest ? boardLatest.html : previous, input: input } : null;
      boardLatest = { hash: hash, html: input };
      boardImmediate = Object.create(null);
      boardAdmitUserCloses(input.topics);
      // Replay held keys even on a metadata-only tail.
      var priorPending = boardPending;
      var changes = input.projections ? new Set(boardJsonDirty) : input.order;
      if (input.projections) Object.keys(boardPending).forEach(function (name) { changes.add(name); });
      boardPending = Object.create(null);
      if (boardJsonRetryPending) {
        boardJsonRetryPending = false; boardJsonStats.retries++;
        // patchTopic retries deferred leaves against the latest projection.
      }
      var perTopic = boardJsonOverviewHolding();
      var previewTouched = false;
      function fallbackTopic(name, section, reason) {
        boardJsonStats.slowReasons[reason]++;
        if (!perTopic) { unpatched[name] = true; fallback = true; return; }
        if (!input.topics || !Object.prototype.hasOwnProperty.call(input.topics, name) || !input.hashes[name]) {
          unpatched[name] = true; fallback = true; return;
        }
        boardJsonStats.slow++;
        if (section && boardJsonEditorHeld(name, section)) {
          boardPending[name] = window.WsBoardSelection && window.WsBoardSelection.activeIn(section) ? "selection" : "edit";
          unpatched[name] = true;
          return;
        }
        var live = boardJsonPreviewTopic(name);
        if (live) {
          var wantTh = input.hashes[name] || (boardJsonCtrl.topic(name) && boardJsonCtrl.topic(name).th);
          patchOverviewPreview(input, previous);
          var after = boardJsonPreviewTopic(name);
          if (after && after.getAttribute("data-th") === wantTh) {
            boardSeen["t:" + name] = after.getAttribute("data-th") || input.hashes[name];
            boardJsonAdopt(after);
            delete boardPending[name];
            return;
          }
          unpatched[name] = true;
          if (after) boardPending[name] = window.WsBoardSelection && window.WsBoardSelection.activeIn(after) ? "selection" : "edit";
          return;
        }
        var source = input.topics[name];
        if (!source || !source.cloneNode || !section) {
          if (!source && !section) { delete boardPending[name]; return; }
          unpatched[name] = true;
          if (section) boardPending[name] = window.WsBoardSelection && window.WsBoardSelection.activeIn(section) ? "selection" : "edit";
          return;
        }
        var incoming = source.cloneNode(true), h = input.hashes[name] || incoming.getAttribute("data-th");
        if (boardRendered && boardRendered.topics) {
          if (boardRendered === previous || !boardRendered.staged) {
            var shown = Object.create(boardRendered);
            shown.staged = true;
            shown.topics = Object.defineProperties(Object.create(null), Object.getOwnPropertyDescriptors(boardRendered.topics));
            shown.hashes = Object.assign(Object.create(null), Object.prototype.hasOwnProperty.call(boardRendered, "hashes") ? boardRendered.hashes : null);
            boardRendered = shown;
          }
          Object.defineProperty(boardRendered.topics, name, { value: source.cloneNode(true), writable: true, enumerable: true, configurable: true });
          boardRendered.hashes[name] = h;
        }
        if (section.hasAttribute("data-wb-virtual") && typeof virtualStashUpdate === "function" && virtualStashUpdate(section, incoming)) {
          boardSeen["t:" + name] = h;
          boardJsonStats.patched++; boardJsonStats.mutations++; mutations++;
          delete boardPending[name];
          return;
        }
        var newlyClosed = !!(section.classList && !section.classList.contains("closed") && incoming.classList && incoming.classList.contains("closed"));
        var taken = null;
        if (section.hasAttribute("data-wb-virtual")) {
          taken = typeof virtualTakeCollapsed === "function" ? virtualTakeCollapsed(name) : null;
          if (!taken && typeof virtualDropCollapsed === "function") virtualDropCollapsed(name);
        }
        if (newlyClosed) {
          if (typeof forgetOpen === "function") { forgetOpen(section); forgetOpen(incoming); }
          if (taken) {
            taken.openDetails = null;
            if (taken.stashed) forgetOpen(taken.stashed);
            if (taken.children) taken.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
          }
        }
        if (window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(section)) window.WsCards.wrap(incoming);
        var answers = typeof readAnswers === "function" ? readAnswers(section) : null;
        var prevTopic = previous && previous.topics ? previous.topics[name] : null;
        var answerChoiceResets = answers && typeof boardChoiceResets === "function" ? boardChoiceResets(prevTopic, incoming, answers) : Object.create(null);
        if (taken && taken.answers && typeof boardChoiceResets === "function") {
          var takenResets = boardChoiceResets(prevTopic, incoming, taken.answers);
          Object.keys(takenResets).forEach(function (id) { answerChoiceResets[id] = true; });
        }
        var frameH = typeof frameHeights === "function" ? frameHeights(section) : null;
        var history = window.wbHistory && window.wbHistory.capture ? window.wbHistory.capture(section) : null;
        var scrollTop = section.scrollTop;
        var hadLive = section.hasAttribute("data-overview-live");
        var hadHere = section.classList && section.classList.contains("overview-here");
        var g = typeof frameGraftable === "function" ? frameGraftable(section, incoming) : null;
        if (typeof boardSheetGraftable === "function") g = boardSheetGraftable(section, incoming, g) || g;
        var reuse = typeof frameKeep === "function" ? frameKeep([{ old: section, n: incoming, g: g }]) : null;
        var target = section;
        if (g) {
          if (g.sheet && typeof boardSheetGraft === "function") boardSheetGraft(g);
          else if (typeof frameGraft === "function") frameGraft(g);
        } else if (section.parentNode) {
          section.parentNode.replaceChild(incoming, section);
          target = incoming;
        } else {
          if (reuse && typeof frameKept === "function") frameKept(reuse);
          unpatched[name] = true;
          boardPending[name] = window.WsBoardSelection && window.WsBoardSelection.activeIn(section) ? "selection" : "edit";
          return;
        }
        if (reuse && typeof frameKept === "function") frameKept(reuse);
        if (hadLive) target.setAttribute("data-overview-live", "");
        if (hadHere) target.classList.add("overview-here");
        if (typeof bandBoard === "function") bandBoard(target);
        if (window.wbHistory) {
          window.wbHistory.init(target);
          window.wbHistory.restore(target, history);
          if (taken && taken.history) window.wbHistory.restore(target, taken.history);
        }
        if (typeof watchBoard === "function") watchBoard(target);
        if (typeof restoreOpen === "function") restoreOpen(target);
        if (typeof fmtTimes === "function") fmtTimes(target);
        if (typeof sweepOutImgs === "function") sweepOutImgs(target);
        if (frameH && typeof setFrameHeights === "function") setFrameHeights(target, frameH);
        if (taken && taken.frameH && typeof setFrameHeights === "function") setFrameHeights(target, taken.frameH);
        if (typeof mountFrames === "function") mountFrames(target);
        if (answers && typeof writeAnswers === "function") writeAnswers(target, answers, answerChoiceResets);
        if (taken && taken.answers && typeof writeAnswers === "function") writeAnswers(target, taken.answers, answerChoiceResets);
        target.scrollTop = scrollTop || (taken && taken.scrollTop) || 0;
        if (window.WsBoardNotes && window.WsBoardNotes.syncPills) window.WsBoardNotes.syncPills(target);
        if (window.WsTopicReply) window.WsTopicReply.bind(target);
        if (window.BoardPopupComposer && window.BoardPopupComposer.shared().reanchor) window.BoardPopupComposer.shared().reanchor(target);
        if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate();
        if (window.WsCards && window.WsCards.syncUnheldAsks) window.WsCards.syncUnheldAsks();
        boardJsonBindInserted(target, [target]);
        boardJsonAdopt(target);
        if (typeof indexFrames === "function") indexFrames(target);
        if (typeof virtualRefreshTopic === "function") virtualRefreshTopic(target);
        if (typeof mermaid === "function") mermaid([target]);
        if (typeof math === "function") math([target]);
        if (window.wbForm) window.wbForm();
        boardSeen["t:" + name] = h;
        boardJsonStats.mutations++;
        mutations++; insertedTotal++;
        delete boardPending[name];
      }
      changes.forEach(function (name) {
        var section = boardJsonSection(name);
        if (!section) {
          boardJsonStats.slowReasons.missing++; unpatched[name] = true; fallback = true; return;
        }
        var previewSection = perTopic && boardJsonPreviewTopic(name) === section;
        if (section.hasAttribute("data-wb-virtual")) {
          // The placeholder still proves its unchanged canonical bytes. Leave
          // its detached history and frame lifecycle with the virtual store.
          if (section.getAttribute("data-th") === input.hashes[name]) { boardSeen["t:" + name] = input.hashes[name]; return; }
          var prior = previous && previous.projections && previous.projections[name];
          var inc = prior && boardJsonCtrl.virtualHeader(section, prior);
          var head = inc && section.querySelector(":scope > .tophead");
          if (head && (boardJsonExternalProtection(head) || boardJsonModule.defaultIsProtected(head, boardJsonComposition.isComposing))) {
            boardPending[name] = window.WsBoardSelection && window.WsBoardSelection.activeIn(head) ? "selection" : "edit";
            boardJsonStats.deferred++; return;
          }
          if (head && virtualStashUpdate(section, inc, true)) {
            boardSeen["t:" + name] = input.hashes[name];
            boardJsonStats.patched++; boardJsonStats.mutations++;
            if (previewSection) previewTouched = true;
            return;
          }
          if (perTopic) { fallbackTopic(name, section, "virtual"); return; }
          boardJsonStats.slowReasons.virtual++; unpatched[name] = true; fallback = true; return;
        }
        if (boardJsonFramePending[name]) boardJsonStats.slowReasons.framePending++;
        if (boardJsonAdopt(section)) { boardJsonStats.adopted++; boardSeen["t:" + name] = input.hashes[name]; return; }
        var before = boardJsonCtrl.applied(name), after = boardJsonCtrl.topic(name);
        var historyChanged = boardJsonModule.historyOrderChanged(before, after);
        var version = historyChanged && input.projections && boardJsonModule.panelVersions(before, after).length;
        var history = window.wbHistory && historyChanged && !version ? window.wbHistory.capture(section) : null;
        // The history lifecycle owns loaded pages and system-run boundaries.
        // Preserve its canonical replay when membership crosses either one,
        // unless an editor, popup or note draft owns the topic: a legacy swap
        // would clobber it, so keyed protection and conflict deferral win.
        if (history && !boardJsonEditorHeld(name, section) && (history.some(function (saved) { return saved.loaded.length || saved.pending.length; }) ||
          before.entries_order.some(function (key) { return !after.entries[key]; }))) {
          if (perTopic) { fallbackTopic(name, section, "history"); return; }
          boardJsonStats.slowReasons.history++; unpatched[name] = true; fallback = true; return;
        }
        var result = boardJsonCtrl.patchTopic(section, name);
        boardJsonCount(result);
        mutations += result.mutations;
        insertedTotal += result.inserted.length;
        if (result.status === "fallback") {
          var reason = version ? "panelVersion" : section.querySelector(".wb-history") ? "history" : "projection";
          if (perTopic) { fallbackTopic(name, section, reason); return; }
          boardJsonStats.slowReasons[reason]++;
          unpatched[name] = true; fallback = true; return;
        }
        if (previewSection && (result.mutations || result.inserted.length)) previewTouched = true;
        var appliedAfter = boardJsonCtrl.applied(name);
        var target = change.motion;
        if (target && target.topic === name && result.mutations && appliedAfter) {
          // A partial projection shares its retained node with the displayed
          // baseline. Only admit the leaf that actually took the new bytes.
          var prior = before && before.nodes[target.key], current = appliedAfter.nodes[target.key];
          if (current && current !== prior && (!prior || prior.ref !== current.ref ||
              prior.slots?.length !== current.slots?.length ||
              current.slots?.some(function (ref, i) { return prior.slots?.[i] !== ref; }))) target.section = section;
        }
        if (historyChanged) anyHistoryChanged = true;
        if (boardJsonModule.appliedItemsChanged(before, appliedAfter)) anyItemsChanged = true;
        if (historyChanged && (result.mutations || result.inserted.length)) {
          vpBindSec(section);
        } else {
          if (result.inserted.length) boardJsonBindInserted(section, result.inserted);
          if (result.mutations && window.wbAgo) window.wbAgo(section);
        }
        boardSeen["t:" + name] = section.getAttribute("data-th");
        if (result.status === "deferred") {
          boardPending[name] = window.WsBoardSelection && window.WsBoardSelection.activeIn(section) ? "selection" : "edit";
        }
        else delete boardPending[name];
      });
      // Commit successful keyed patches before staging the remaining topics.
      boardRendered = input;
      if ((Object.keys(boardPending).length || Object.keys(unpatched).length) && previous) {
        var displayed = Object.create(input), topics = Object.create(null);
        displayed.hashes = Object.assign(Object.create(null), input.hashes);
        displayed.projections = Object.assign(Object.create(null), input.projections);
        input.order.forEach(function (name) {
          var held = boardPending[name] || unpatched[name];
          var descriptor = Object.getOwnPropertyDescriptor(held ? previous.topics : input.topics, name);
          if (descriptor) Object.defineProperty(topics, name, descriptor);
          if (!held) return;
          displayed.hashes[name] = descriptor && (previous.hashes && previous.hashes[name] || topicSeen(previous.topics[name]));
          displayed.projections[name] = boardPending[name] && boardJsonCtrl.applied(name) ||
            previous.projections && previous.projections[name];
        });
        // A held removal has no slot in input.order. Staging still needs
        // its prior descriptor and hold reason to retry or release it.
        Object.keys(unpatched).forEach(function (name) {
          if (!priorPending[name]) return;
          boardPending[name] = priorPending[name];
          if (!input.hashes[name]) {
            var old = Object.getOwnPropertyDescriptor(previous.topics, name);
            if (old) Object.defineProperty(topics, name, old);
          }
        });
        displayed.topics = topics; boardRendered = displayed;
      }
      if (!fallback && !boardJsonModule.patchBoardShell(el, boardJsonAppliedShell, input.shellHTML, boardJsonHydrate, function (n) { return wsT("wb.closed.showmore", n); })) {
        boardJsonStats.slowReasons.shell++; fallback = true;
      }
      if (!fallback && reorder && !boardJsonReorder(el, input.order)) {
        boardJsonStats.slowReasons.order++; fallback = true;
      }
      if (fallback) {
        boardJsonStats.slow++;
        boardJsonLegacyApply = { token: token, change: change };
        // Offer against the prior canonical input.
        boardLatest = latest;
        try { return swap("board", hash, input, true); }
        finally { boardJsonLegacyApply = false; }
        return;
      }
      boardJsonDirty.clear(); boardJsonOrderDirty = false;
      boardJsonAppliedShell = input.shellHTML;
      if (el.getAttribute("data-h") !== hash) el.setAttribute("data-h", hash);
      var framePending = Object.keys(boardJsonFramePending).length > 0;
      var reconcileDirty = boardJsonReconcileDirty;
      // Keep staging and CSR lifecycle bookkeeping even when canonical bytes
      // produced no DOM changes. Global reconciliation would only dirty style.
      if (insertedTotal || reconcileDirty || shellChanged || framePending) {
        indexFrames();
      }
      if (mutations || reconcileDirty || shellChanged || framePending) {
        if (window.wbForm && (shellChanged || reconcileDirty || anyItemsChanged)) window.wbForm();
        bindCapsuleNotes(); applySent(true); syncChips();
        if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
        boardJsonReconcileDirty = false;
      }
      boardJsonFramePending = Object.create(null);
      boardRecordPending();
      var pill = window.wbPill, pendingCount = boardPendingNames().length;
      if (shellChanged || reconcileDirty || anyHistoryChanged || anyItemsChanged || insertedTotal ||
          pendingCount || !pill || pill.pending !== pendingCount || pill.home !== boardHome || pill.apply !== boardApplyPending) {
        boardPendingBadge();
      }
      boardHoldIndicators(); boardApplied();
      if (perTopic) {
        var ov = window.WsOverview;
        var liveNow = ov && ov.previewNode ? ov.previewNode() : null;
        if (liveNow && liveNow.isConnected && previewTouched && ov && ov.syncPlaceholder) ov.syncPlaceholder(liveNow, true);
        if (ov && typeof ov.refresh === "function") ov.refresh();
      }
    }
  }
  function boardJsonApplied(input, previous) {
    if (!boardJsonActive || !input || !input.boardJson) return;
    boardJsonRetryPending = false; boardJsonReconcileDirty = false;
    // Staging copies only the hashes and lazy markup. Carry the matching
    // typed facts for collapsed topics without pinning their dictionary refs.
    if (boardRendered && input.projections) {
      var held = Object.keys(boardPending);
      boardRendered.projections = held.length ? Object.assign(Object.create(null), input.projections) : input.projections;
      held.forEach(function (name) {
        var prior = previous && previous.projections && previous.projections[name];
        if (prior && prior.th === boardRendered.hashes[name]) boardRendered.projections[name] = prior;
        else delete boardRendered.projections[name];
      });
    }
    if (input === boardJsonInput) { boardJsonDirty.clear(); boardJsonOrderDirty = false; }
    boardJsonSlow = false; boardJsonAppliedShell = input.shellHTML; boardJsonFramePending = Object.create(null); boardJsonAdoptAll();
  }
  // Editors that can hold a board topic: anything in the board's boxes (docked
  // topics included), the shared popup on the body, and the open topic reply.
  function boardJsonEditorTarget(target) {
    if (!target) return false;
    if (inBoard(target)) {
      var topic = target.closest && target.closest("section.topic[data-topic]");
      return !topic || !!boardPending[topic.getAttribute("data-topic")];
    }
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared(), el = popup && popup.getElement();
    if (el && el.contains(target)) return true;
    var bar = window.WsTopicReply && window.WsTopicReply.activeBar();
    return !!(bar && bar.contains(target));
  }
  // Disconnected editors can signal completion by topic on the document.
  function boardJsonRetry(event) {
    // A queued retry alone does not imply outstanding work.
    if (!boardJsonActive || !boardJsonInput || boardJsonRetryPending || (!Object.keys(boardPending).length && !boardJsonReconcileDirty) || pageHidden()) return;
    if (event && event.type === "wb:note-change") {
      var detail = event.detail;
      if (detail && (detail.reason === "input" || (detail.topic && !boardPending[detail.topic]))) return;
    } else if (event && !boardJsonEditorTarget(event.target)) return;
    boardJsonRetryPending = true;
    queueRegionApply({ name: "board", hash: boardJsonInput.rev, html: boardJsonInput });
  }
  doc.addEventListener("focusout", boardJsonRetry);
  doc.addEventListener("compositionend", boardJsonRetry);
  doc.addEventListener("wb:note-change", boardJsonRetry);
  onSessionReset(function () { boardMotionReset(); boardJsonDowngrade(); if (boardJsonModule) boardJsonCreate(); });
