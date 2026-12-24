  // Classic integration only: the module owns projection validation and DOM patches;
  // transport, visibility and coalescing remain with the region scheduler.
  var boardJsonModule = null, boardJsonCtrl = null, boardJsonInput = null;
  var boardJsonActive = false, boardJsonReady = false, boardJsonBoot = null;
  var boardJsonReconcileDirty = false, boardJsonOrderDirty = false;
  var boardJsonDirty = new Set();
  var boardJsonRetryPending = false, boardJsonLegacyApply = false, boardJsonFramePending = Object.create(null);
  var boardJsonSlow = true, boardJsonShell = "", boardJsonShellRef = null, boardJsonAppliedShell = "";
  var boardJsonStats = window.__wsBoardJsonStats = { snapshots: 0, deltas: 0, patched: 0, deferred: 0, fallback: 0, slow: 0, rejections: 0, downgrades: 0, inserted: 0, mutations: 0, retries: 0, adopted: 0, slowReasons: { overview: 0, coalesced: 0, missing: 0, virtual: 0, framePending: 0, shell: 0, order: 0, removed: 0, panelVersion: 0, history: 0, projection: 0 } };
  // The shared form calls wbLatestLog.init after each bind. Install the
  // dashboard owner before the first bind so standalone's document observer
  // and three-second blink never run alongside the transaction below.
  var boardMotionActive = null, boardMotionLast = null;
  var boardMotionLive = null;
  var boardMotionMedia = window.matchMedia?.("(prefers-reduced-motion: reduce)");
  var boardMotionReduced = boardMotionMedia?.matches;
  boardMotionMedia?.addEventListener?.("change", function (event) {
    boardMotionReduced = event.matches;
    if (boardMotionReduced) boardMotionReset();
  });
  function boardMotionCancel(root) {
    var active = boardMotionActive;
    if (active && (!root || root.contains(active.node))) active.stop();
  }
  window.wbLatestLog = { init: function () {}, cancel: boardMotionCancel };
  function boardMotionReset() {
    boardMotionCancel();
    boardMotionLast = null;
    boardMotionLive = null;
  }
  doc.addEventListener("ws-page-visibility", function () {
    if (pageHidden()) boardMotionReset();
  });
  // Follow only live deltas from the displayed baseline. Clearing the weak
  // marker on hide also quiets a pending apply and any coalesced successors
  // without changing its canonical unread/follow facts.
  function boardMotionDelta(previous, next) {
    var live = previous && (boardLatest?.html === previous || boardMotionLive?.deref() === previous);
    boardMotionLive = live && !pageHidden() && !boardMotionReduced && typeof WeakRef === "function" ? new WeakRef(next) : null;
  }
  function boardMotionPrune() {
    if (boardMotionActive && !boardMotionActive.node.isConnected) boardMotionCancel();
  }
  function boardMotionOffer(change, name, key, id, kind) {
    if (kind === "modified") {
      if (change.arrivals) return;
      if (change.edits) { change.motion = null; return; }
      change.edits = true;
    }
    // Cold evictions may have only scalar metadata left when a fallback
    // installs their body. Inspect the bounded indexes before it takes them.
    if ((typeof virtualStore !== "undefined" && virtualStore.has(name)) ||
        (typeof virtualEvictedMeta !== "undefined" && virtualEvictedMeta.has(name))) {
      change.motion = null; return;
    }
    change.motion = { topic: name, key: key, id: id, kind: kind };
  }
  function boardMotionPlay(change, input) {
    if (!change || !input || boardLatest?.html !== input || boardMotionLive?.deref() !== input ||
        (input.boardJson && input !== boardJsonInput)) return;
    var target = change.motion;
    if (change.arrivals) {
      var now = Date.now(), burst = boardMotionLast !== null && now - boardMotionLast < 200;
      boardMotionLast = now;
      if (change.arrivals !== 1 || burst) { boardMotionCancel(); return; }
    }
    if (!target || !target.section || !window.IntersectionObserver ||
        pageHidden() || boardMotionReduced) return;
    // IDs are unique in this document. Verify the exact admitted section,
    // since a staged revision or a restored history range can reuse an ID.
    var node = doc.getElementById(target.id);
    if (!node || !node.isConnected || !target.section.contains(node) || !node.animate ||
        !node.matches(".wb-entry, .wb-pair-reply, .card.policy, .arow, .ckrow")) return;
    boardMotionCancel();
    boardMotionWatch(node, target.kind, boardMotionLive);
  }
  // Keep only the one live target, never the apply closure, topic projection
  // or prior snapshot. A first non-intersection consumes the effect too.
  function boardMotionWatch(node, kind, revision) {
    var animations = [], started = false;
    var observer = new window.IntersectionObserver(function (records) {
      if (boardMotionActive !== owner) return;
      var entry = records[records.length - 1];
      if (!entry?.isIntersecting || !entry.intersectionRatio || !node.isConnected ||
          pageHidden() || boardMotionReduced) return stop();
      if (started) return;
      if (boardMotionLive !== revision || node.closest(".historical, .wb-entry.system, [data-kind=system], [hidden], [inert], [data-state-filtered], " +
                       "[data-wb-virtual], [data-wb-offwindow], [data-size=fold], [data-has-panel-max], details:not([open])") ||
          window.WsBoardSelection?.activeIn(node)) return stop();
      // Older WAAPI implementations silently apply pseudo-element frames
      // to the host. Never fade a card to zero on those engines.
      var pseudo = window.KeyframeEffect && "pseudoElement" in window.KeyframeEffect.prototype;
      if (!pseudo && kind !== "entry") return stop();
      started = true;
      try {
        node.setAttribute("data-wb-motion", kind);
        if (kind === "entry") {
          play("wb-entry-arrival", 200, [
            { opacity: 0.55, transform: "translateY(-3px)" },
            { opacity: 1, transform: "none" }
          ]);
          if (pseudo) play("wb-entry-dots", 200, [
            { opacity: 0.95, transform: "translateY(2px)" },
            { opacity: 0, transform: "none" }
          ], "::after");
        } else {
          play("wb-card-wash", 500, [{ opacity: 1 }, { opacity: 0 }], "::after");
        }
      } catch (_) { stop(); }
    });
    function play(id, duration, frames, pseudoElement) {
      var animation = node.animate(frames, { id: id, duration: duration, easing: "ease-out", pseudoElement: pseudoElement });
      animations.push(animation);
      animation.onfinish = animation.oncancel = stop;
    }
    function stop() {
      if (boardMotionActive !== owner) return;
      boardMotionActive = null;
      observer.disconnect();
      window.removeEventListener("pagehide", stop);
      animations.forEach(function (animation) {
        animation.onfinish = animation.oncancel = null;
        animation.cancel();
      });
      if (started) node.removeAttribute("data-wb-motion");
    }
    var owner = boardMotionActive = { node: node, stop: stop };
    window.addEventListener("pagehide", stop);
    observer.observe(node);
  }
  function boardJsonHydrate(n) {
    mermaid([n]); math([n]);
    restoreOpen(n); fmtTimes(n); sweepOutImgs(n); watchBoard(n);
    if (window.wbHistory) window.wbHistory.init(n);
    mountFrames(n);
  }
  // Bind notes by item, panel or reply key, never by ancestor topic.
  function boardJsonDraft(card) {
    var id = card.getAttribute("data-id"), topic = card.closest("section.topic[data-topic]");
    var name = topic && topic.getAttribute("data-topic"), panel = card.getAttribute("data-panel");
    var replyTopic = card.getAttribute("data-treply-topic");
    var key = id ? "item:" + id : panel && name ? "panel:" + name + ":" + panel :
      replyTopic ? "topic:" + replyTopic : card.getAttribute("data-bpc-key");
    if (!key || !/^(item|panel|topic):/.test(key)) return null;
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared(), reply = window.WsTopicReply;
    var target = popup && popup.isOpen() && popup.currentTarget();
    var editor = target && target.key === key ? popup : reply && reply.isOpen() && reply.activeKey() === key ? reply : null;
    var notes = window.WsBoardNotes, saved = notes && notes.get(key);
    var text = editor ? editor.getValue() : saved && saved.text;
    return { key: key, editor: editor, saved: saved, text: text || null,
      stale: !!((saved && saved.topic && saved.topic !== name) ||
        (editor === popup && target && ((target.topic && target.topic !== name) ||
          (target.anchorEl && !card.contains(target.anchorEl)))) ||
        (editor && saved && saved.text !== text)) };
  }
  function boardJsonExternalProtection(el) {
    if (window.WsBoardSelection && window.WsBoardSelection.frameIn(el)) return true;
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.isOpen() && popup.currentTarget();
    if (target && target.anchorEl && el.contains(target.anchorEl)) return true;
    var reply = window.WsTopicReply;
    return !!(reply && reply.isOpen() && el.contains(reply.activeBar()));
  }
  function boardJsonCreate() {
    var controller = boardJsonModule.createBoardJson({
      isProtected: boardJsonExternalProtection,
      draftOwner: {
        isCurrent: function (card) {
          return controller === boardJsonCtrl && inBoard(card) && (!card.id || doc.getElementById(card.id) === card);
        },
        revision: function (card) { return boardJsonDraft(card)?.saved?.updatedAt; },
        text: function (card) {
          var draft = boardJsonDraft(card);
          return draft && draft.text;
        },
        release: function (card, expected) {
          // A clipboard prompt can span edits, a session switch or a downgrade.
          if (controller !== boardJsonCtrl || !card.isConnected || boardJsonComposition.isComposing(card) ||
              (window.WsBoardSelection && window.WsBoardSelection.activeIn(card))) return false;
          var draft = boardJsonDraft(card);
          if (!draft) return expected === null;
          if (draft.stale || draft.text !== expected) return false;
          if (draft.editor) {
            var root = draft.editor === window.WsTopicReply ? draft.editor.activeBar() : draft.editor.getElement();
            if (boardJsonComposition.isComposing(root)) return false;
            draft.editor.discard();
          } else if (draft.saved) {
            window.WsBoardNotes.delete(draft.key);
            syncBoardNote(card, { key: draft.key, reason: "discard" });
          }
          return controller === boardJsonCtrl && card.isConnected;
        }
      },
      wsT: wsT, hydrate: boardJsonHydrate,
      composing: boardJsonComposition.isComposing,
      onChoiceReset: function (card) {
        if (controller !== boardJsonCtrl || !card || !card.isConnected) return;
        boardChoiceResetNotice(card);
        queueDraft();
        boardJsonReconcileDirty = true;
      },
      replacePanelFrame: function (old, incoming) {
        var sheet = old.closest(".entry-panel[data-max]"), parent = incoming.parentElement;
        q(".doc-frame-next", old.parentElement).forEach(function (f) { if (f.wbOld === old) boardSheetCancel(f); });
        parent.moveBefore(old, incoming);
        incoming.remove();
        boardSheetFrame(old, incoming, sheet);
      },
      replaceSlot: function (host, fragment, previous, replace) {
        if (!(fragment.html || "").includes("doc-frame")) return replace();
        var incoming = doc.createElement("div");
        boardJsonModule.appendHTML(incoming, fragment.html || "");
        var current = host.querySelectorAll(".doc-frame:not(.doc-frame-next)");
        var frames = incoming.querySelectorAll(".doc-frame");
        if (current.length !== 1 || frames.length !== 1) return replace();
        var old = current[0], next = frames[0];
        if (old.getAttribute("data-doc-key") !== next.getAttribute("data-doc-key")) return replace();
        // The frame lifecycle owns mounting, paint promotion and sheet geometry.
        // A changed document must not block unrelated item-conflict patches.
        boardSheetFrame(old, next, old.closest(".entry-panel[data-max]"));
        var pending = host.querySelector(".doc-frame-next");
        return pending ? [pending] : [];
      },
      onConflictDismissed: function (topicName, _, result) {
        if (controller !== boardJsonCtrl) return;
        boardJsonCount(result);
        if (result.inserted && result.inserted.length) {
          boardJsonBindInserted(anchorNode("t:" + topicName), result.inserted);
        }
        if (!boardJsonActive) return boardScheduleFlushViewed();
        if (result.mutations) boardJsonReconcileDirty = true;
        boardJsonRetry();
      }
    });
    boardJsonCtrl = controller;
  }
  var boardJsonComposition = null;
  function boardJsonStart() {
    if (boardJsonBoot) return boardJsonBoot;
    var url = root.dataset.boardJsonModule, off = false;
    try { off = localStorage.getItem("ws.boardJson") === "0"; } catch (_) {}
    if (!url || off) { boardJsonReady = true; return boardJsonBoot = Promise.resolve(); }
    boardJsonBoot = new Promise(function (done) {
      var settled = false;
      function finish(mod) {
        if (settled) return;
        settled = true; clearTimeout(timer);
        if (mod && typeof mod.createBoardJson === "function" && typeof mod.createCompositionTracker === "function" && typeof mod.patchBoardShell === "function") {
          try {
            boardJsonModule = mod;
            boardJsonComposition = mod.createCompositionTracker(doc);
            boardJsonCreate();
            if (typeof mod.boardUpdateFacts !== "function" || typeof mod.panelVersions !== "function" || typeof mod.boardOrderSlots !== "function" ||
                typeof mod.historyOrderChanged !== "function" || typeof mod.appliedItemsChanged !== "function" ||
                typeof mod.defaultIsProtected !== "function" || typeof boardJsonCtrl.virtualHeader !== "function" || typeof boardJsonCtrl.resetProjection !== "function") {
              throw new Error("Incompatible board module");
            }
          } catch (_) {
            try { if (boardJsonComposition && typeof boardJsonComposition.dispose === "function") boardJsonComposition.dispose(); } catch (_) {}
            boardJsonModule = boardJsonComposition = boardJsonCtrl = null;
          }
        }
        boardJsonReady = true; done();
      }
      var timer = setTimeout(function () { finish(null); }, 1500);
      import(url).then(finish, function () { finish(null); });
    });
    return boardJsonBoot;
  }
  function boardJsonQuery(withoutBoard) {
    if (!boardJsonCtrl || shell || worktree || mode === "index") return "";
    return "&board_json_v1=1" + (!withoutBoard && boardJsonCtrl.rev() ? "&board_json_rev=" + encodeURIComponent(boardJsonCtrl.rev()) : "");
  }
  function boardJsonDowngrade() {
    if (boardJsonActive) { boardMotionReset(); boardJsonStats.downgrades++; }
    boardJsonActive = false; boardJsonInput = null; boardJsonSlow = true; boardJsonRetryPending = false; boardJsonReconcileDirty = false;
    boardJsonDirty.clear(); boardJsonOrderDirty = false;
    boardJsonShellRef = null; boardJsonAppliedShell = ""; boardJsonFramePending = Object.create(null);
    if (boardJsonCtrl) boardJsonCtrl.resetProjection();
  }
  function boardJsonReject() {
    boardJsonStats.rejections++;
    boardJsonDowngrade();
    delete streamBaselines.board;
  }
  // Lazy legacy-reader views of one canonical input. They live outside
  // boardJsonReceive on purpose: a getter sharing its scope would retain that
  // call's previous input (`old`) and delta, chaining every input received.
  function boardJsonLazyTopic(render) {
    var node = null;
    return { enumerable: true, configurable: true,
      get: function () { if (!node) node = frag(render()).firstElementChild; return node; },
      set: function (n) { node = n; } };
  }
  function boardJsonLazyAfter(tail) {
    var after = null;
    return { get: function () { if (!after) after = Array.from(frag(tail).childNodes); return after; } };
  }
  function boardJsonReceive(ev, snapshot) {
    if (!boardJsonCtrl) return null;
    var result = snapshot ? boardJsonCtrl.applySnapshot(ev) : boardJsonCtrl.applyDelta(ev);
    if (!result.ok) return null;
    if (snapshot) boardMotionReset();
    boardJsonActive = true;
    boardJsonStats[snapshot ? "snapshots" : "deltas"]++;
    var sh = boardJsonCtrl.shell(), old = boardJsonInput;
    var shellChanged = sh.ref !== boardJsonShellRef;
    // A reveal or reconnect may be coalesced with subsequent deltas before
    // the region queue drains. Never turn that bulk apply into live motion.
    var restoring = snapshot || pageHidden() || !!(old && old.snapshot && boardLatest?.html !== old);
    if (shellChanged) { boardJsonShell = boardJsonCtrl.assembleShell(); boardJsonShellRef = sh.ref; }
    var frameChanged = !snapshot && Object.keys(ev.content_dict || {}).some(function (key) { return ev.content_dict[key].kind === "framed_doc"; });
    // Several deltas can land before a write. Compare the final permutation
    // against the last displayed input, even if the last delta omitted order.
    if (snapshot || result.orderChanged) boardJsonOrderDirty = true;
    if (snapshot) boardJsonDirty.clear();
    (snapshot ? result.topics : result.changedTopics).forEach(function (name) { boardJsonDirty.add(name); });
    if (old && !snapshot && !result.orderChanged && !result.changedTopics.length && !shellChanged) {
      // Revision-only deltas share immutable captures, with no topic walk
      // and no prototype chain retaining prior transport inputs.
      var same = Object.defineProperties({}, Object.getOwnPropertyDescriptors(old));
      same.rev = boardJsonCtrl.rev(); same.initial = false; same.snapshot = restoring; same.forced = !!(old && old.forced && boardJsonSlow);
      if (!restoring) boardMotionDelta(old, same);
      boardJsonInput = same;
      return same;
    }
    var topics = Object.create(null), order = boardJsonCtrl.order().slice(), afterHTML = "";
    var removedCount = !snapshot && result.removedTopics ? result.removedTopics.length : 0;
    if (snapshot && old && old.boardJson) {
      var keptNames = Object.create(null);
      order.forEach(function (name) { keptNames[name] = true; });
      (old.order || []).forEach(function (name) { if (!keptNames[name]) removedCount++; });
    }
    if (removedCount) {
      boardJsonStats.slowReasons.removed++;
      boardJsonSlow = true;
    }
    var projections = Object.create(null), hashes = Object.create(null);
    order.forEach(function (name) {
      var t = boardJsonCtrl.topic(name), prev = old && old.topics;
      projections[name] = t; hashes[name] = t.th;
      var applied = boardJsonCtrl.applied(name);
      if (frameChanged && applied && applied.th !== t.th && Object.keys(t.nodes).some(function (key) {
        var before = applied.nodes[key], prior = before && before.slots || [];
        return (t.nodes[key].slots || []).some(function (ref) {
          return prior.indexOf(ref) < 0 && ev.content_dict[ref] && ev.content_dict[ref].kind === "framed_doc";
        });
      })) boardJsonFramePending[name] = true;
      var descriptor = prev && Object.getOwnPropertyDescriptor(prev, name);
      if (descriptor && old.hashes[name] === t.th) Object.defineProperty(topics, name, descriptor);
      else {
        // Retain immutable canonical bytes, never formatted live DOM. Parsing is
        // deferred until a legacy reader (staging, restore, relay) needs this topic.
        Object.defineProperty(topics, name, boardJsonLazyTopic(boardJsonCtrl.captureTopic(name)));
      }
      afterHTML += t.after;
    });
    var input = { boardJson: true, topics: topics, order: order, before: [], hashes: hashes, projections: projections, rev: boardJsonCtrl.rev(), shellHTML: boardJsonShell, initial: snapshot && !old, snapshot: restoring, forced: !snapshot && !!(old && old.forced && boardJsonSlow) };
    Object.defineProperty(input, "after", boardJsonLazyAfter(afterHTML + boardJsonShell));
    if (!restoring) boardMotionDelta(old, input);
    boardJsonInput = input;
    return input;
  }
  var BOARD_JSON_BIND_SEL = '.card.policy[data-id], .ckrow[data-id], .arow[data-id], .srow[data-id], button.pfmention, button[data-bpc-trigger], .bpc-pill-slot[data-bpc-key], button[data-tbar-ask], label.ack > input, .wb-treply[data-treply-topic], a[href^="#item-"], a[href^="#check-"], a[href^="#p"], pre > code, .wb-history, .entry-panel, .wb-entry, .tdoc, .doc-body:not(.framed), .pdg-chip';
  function boardJsonNeedsBind(el) {
    if (!el || el.nodeType !== 1) return false;
    return !!((el.matches && el.matches(BOARD_JSON_BIND_SEL)) || (el.querySelector && el.querySelector(BOARD_JSON_BIND_SEL)));
  }
  function boardJsonBindInserted(section, inserted) {
    if (!inserted || !inserted.length) return;
    var targets = new Set(), replyBound = false;
    for (var i = 0; i < inserted.length; i++) {
      var n = inserted[i];
      if (!n || n.nodeType !== 1 || !n.isConnected || !boardJsonNeedsBind(n)) continue;
      if (n.matches && n.matches(".wb-treply[data-treply-topic]")) {
        if (!replyBound && window.WsTopicReply) {
          replyBound = true;
          window.WsTopicReply.bind(n.parentElement || section || doc);
        }
        if (!n.querySelector || !n.querySelector(BOARD_JSON_BIND_SEL)) continue;
        targets.add(n);
        continue;
      }
      var p = n.parentElement;
      var safeParent = p && p !== section && (!section || section.contains(p)) &&
        !p.classList.contains("wb-history") && !p.classList.contains("history-live") &&
        (!p.querySelector || !p.querySelector(".wb-history"));
      targets.add(safeParent ? p : n);
    }
    if (!targets.size) return;
    var list = Array.from(targets);
    list.forEach(function (target) {
      for (var j = 0; j < list.length; j++) {
        if (list[j] !== target && list[j].contains && list[j].contains(target)) return;
      }
      vpBindSec(target);
    });
  }
  function boardJsonCount(result) {
    boardJsonStats[result.status === "patched" ? "patched" : result.status === "deferred" ? "deferred" : "fallback"]++;
    boardJsonStats.inserted += result.inserted.length;
    boardJsonStats.mutations += result.mutations;
  }
  function boardJsonAdopt(section) {
    if (!boardJsonActive || !boardJsonCtrl || !section || section.hasAttribute("data-wb-virtual")) return false;
    return boardJsonCtrl.adopt(section);
  }
  // The legacy whole-topic editor hold sources (boardStageSnap): keyed
  // patching protects these itself, so no legacy swap may replace them.
  function boardJsonEditorHeld(name, section) {
    if (boardJsonModule.defaultIsProtected(section, boardJsonComposition.isComposing) ||
        boardJsonExternalProtection(section) || section.querySelector(".wb-csr-conflict")) return true;
    var a = doc.activeElement, popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.isOpen() ? popup.currentTarget() : null;
    if ((target && target.topic === name) ||
        (window.WsTopicReply && window.WsTopicReply.isOpen() && window.WsTopicReply.activeTopic() === name) ||
        (editing() && a && section.contains(a))) return true;
    return !!(window.WsBoardNotes && window.WsBoardNotes.entries().some(function (entry) {
      return entry.key.indexOf("mention:") !== 0 && entry.topic === name && entry.text.trim();
    }));
  }
  function boardJsonForget(name) { if (boardJsonCtrl) boardJsonCtrl.forgetApplied(name); }
  boardJsonStats.cache = function () { return boardJsonCtrl && boardJsonCtrl.stats(); };
  function boardJsonOverviewHolding() {
    return !!(window.WsOverview && window.WsOverview.holding && window.WsOverview.holding());
  }
  function boardJsonPreviewLive() {
    var overview = window.WsOverview;
    var live = overview && overview.previewNode ? overview.previewNode() : null;
    return live && live.isConnected ? live : null;
  }
  function boardJsonPreviewTopic(name) {
    var live = boardJsonPreviewLive();
    return live && topicKey(live) === name ? live : null;
  }
  function boardJsonAdoptAll() {
    if (!boardJsonActive) return;
    q("section.topic[data-topic]", region("board")).forEach(boardJsonAdopt);
    if (window.WsCards) window.WsCards.docked().forEach(boardJsonAdopt);
    var preview = boardJsonPreviewLive();
    if (preview) boardJsonAdopt(preview);
  }
  function boardJsonSection(name) {
    var preview = boardJsonPreviewTopic(name);
    if (preview) return preview;
    var cards = window.WsCards;
    if (cards && cards.pinnedTopic && cards.pinnedTopic(name)) {
      var pinned = cards.docked().find(function (n) { return topicKey(n) === name; });
      if (pinned) return pinned;
    }
    // Filtered sections are absent from the visible anchor index.
    var section = anchorNode("t:" + name);
    if (section && section.hasAttribute && section.hasAttribute("data-overview-placeholder")) section = null;
    return section || (boardJsonInput.projections && virtualFindTopic(name));
  }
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
    if (input !== boardJsonInput) { boardJsonStats.slowReasons.coalesced++; return function () {}; }
    var el = region("board"), fallback = false;
    // A matching first snapshot adopts SSR without parsing or patching any topic.
    // Forced resyncs and snapshots whose topic order/count changed (e.g. after
    // boardJsonReject cleared boardJsonInput and a topic was removed) must not
    // be misidentified as an SSR match.
    var sameOrder = boardRendered && Array.isArray(boardRendered.order)
      ? boardRendered.order.length === input.order.length && input.order.every(function (name, i) { return boardRendered.order[i] === name; })
      : (!el || q("section.topic[data-topic]", el).length === input.order.length);
    var allMatch = !input.forced && input.initial && sameOrder && input.order.every(function (name) {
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
          return;
        }
        var fresh = !boardLatest || boardLatest.hash !== hash;
        patch();
        if (token) {
          token.arrivals = fresh ? change.arrivals : 0;
          if (still) token.follow = false;
        }
      } finally { finish(); boardMotionPrune(); }
      if (fresh && !still && !input.snapshot) boardMotionPlay(change, input);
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
          if (!boardRendered.staged) {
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
        try { swap("board", hash, input, true); }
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
