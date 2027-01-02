  // Classic integration only: the module owns projection validation and DOM patches;
  // transport, visibility and coalescing remain with the region scheduler.
  var boardJsonModule = null, boardJsonCtrl = null, boardJsonInput = null;
  var boardJsonVisiblePanels = null;
  var boardJsonActive = false, boardJsonReady = false, boardJsonBoot = null;
  var boardJsonReconcileDirty = false, boardJsonOrderDirty = false;
  var boardJsonDirty = new Set();
  var boardJsonRetryPending = false, boardJsonRejected = false, boardJsonFramePending = Object.create(null);
  var boardJsonShell = "", boardJsonShellRef = null, boardJsonAppliedShell = "";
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
    // A cold eviction may have only scalar metadata before hydration.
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
    restoreOpen(n); fmtTimes(n); sweepOutImgs(n);
    if (window.wbHistory) window.wbHistory.init(n);
    // mountFrames skips its own root, and the patcher may still move a frame
    // placeholder replaced on its own: mount it once the patch is done.
    if (n.matches && n.matches("div.doc-frame")) queueMicrotask(function () { if (n.isConnected) mountFrames(n.parentNode); });
    else mountFrames(n);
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
    return !!window.WsBoardSelection?.frameIn(el);
  }
  function boardJsonReanchor(section) {
    var popup = window.BoardPopupComposer?.shared(), target = popup?.isOpen() && popup.currentTarget();
    if (!target || !target.anchorSelector) return;
    var host = section;
    if (target.key?.startsWith("panel:")) {
      var prefix = "panel:" + topicKey(section) + ":";
      if (!target.key.startsWith(prefix)) return;
      host = doc.getElementById(target.key.slice(prefix.length));
      if (!host || !section.contains(host)) return;
    }
    if (target.anchorEl && host.contains(target.anchorEl)) return;
    var anchor = host.querySelector(target.anchorSelector);
    if (!anchor) return;
    target.anchorEl = anchor;
    anchor.setAttribute("aria-expanded", "true");
    popup._scheduleRepositionOnFrame();
  }
  function boardJsonReplaceFrame(old, incoming) {
    var sheet = old.closest(".entry-panel[data-max]"), parent = incoming.parentElement;
    q(".doc-frame-next", old.parentElement).forEach(function (f) { if (f.wbOld === old) boardSheetCancel(f); });
    parent.moveBefore(old, incoming);
    incoming.remove();
    boardSheetFrame(old, incoming, sheet);
  }
  function boardJsonPatchEntry(live, incoming) {
    return boardJsonModule.patchEntryDerived(live, incoming, {
      isProtected: boardJsonExternalProtection, hydrate: boardJsonHydrate, replacePanelFrame: boardJsonReplaceFrame
    });
  }
  function boardJsonRefresh(section, after) {
    boardJsonReanchor(section);
    window.wbHistory?.refreshEntries?.(section, after, boardJsonPatchEntry);
  }
  function boardJsonCreate() {
    var releaseToken;
    function finishRelease() {
      var token = releaseToken;
      releaseToken = null;
      if (token) BoardScroll.commitUpdate(token);
    }
    var controller = boardJsonModule.createBoardJson({
      isProtected: boardJsonExternalProtection,
      evictedEntries: function (h) { return window.wbHistory.evictedEntries(h); },
      labelFold: typeof window.wbHistory?.labelFold === "function"
        ? function (fold, from, to) { window.wbHistory.labelFold(fold, from, to); }
        : undefined,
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
          if (draft ? draft.stale || draft.text !== expected : expected !== null) return false;
          var editor = draft?.editor;
          if (editor && boardJsonComposition.isComposing(editor === window.WsTopicReply ? editor.activeBar() : editor.getElement())) return false;
          // The controller immediately patches this card after release. Close
          // the token even if the owner vanishes before its callback.
          releaseToken = BoardScroll.beginUpdate("board");
          Promise.resolve().then(finishRelease);
          if (editor) editor.discard();
          else if (draft?.saved) {
            window.WsBoardNotes.delete(draft.key);
            syncBoardNote(card, { key: draft.key, reason: "discard" });
          }
          return controller === boardJsonCtrl && card.isConnected;
        }
      },
      wsT: wsT, hydrate: boardJsonHydrate,
      composing: boardJsonComposition.isComposing,
      keepHistoricalOpen: function (oldPanel, priorArticle) {
        if (!oldPanel) return false;
        if (boardJsonVisiblePanels && boardJsonVisiblePanels.has(oldPanel)) return true;
        var disc = typeof window !== "undefined" && window.wbHistory && window.wbHistory.disclosure;
        if (disc && typeof disc.keyOf === "function" && typeof disc.get === "function") {
          var dk = disc.keyOf(oldPanel);
          if (dk && disc.get(dk) === true) return true;
        }
        if (typeof openKey === "function" && typeof openState === "object" && openState) {
          var ok = openKey(oldPanel);
          if (ok && openState[ok] === true) return true;
        }
        return false;
      },
      onHistoricalOpen: function (historyPanel, priorArticle) {
        if (!historyPanel) return;
        if (typeof openKey === "function" && typeof openState === "object" && openState) {
          var hk = openKey(historyPanel);
          if (hk) openState[hk] = true;
        }
        var disc = typeof window !== "undefined" && window.wbHistory && window.wbHistory.disclosure;
        if (disc && typeof disc.keyOf === "function" && typeof disc.set === "function") {
          var hdk = disc.keyOf(historyPanel);
          if (hdk) disc.set(hdk, true);
        }
        var lazyBody = historyPanel.querySelector && historyPanel.querySelector(":scope > .entry-body[data-lazy]");
        if (lazyBody) {
          if (typeof window !== "undefined" && window.wbHistory && typeof window.wbHistory.loadEntry === "function") {
            window.wbHistory.loadEntry(lazyBody);
          } else {
            Promise.resolve().then(function () {
              if (historyPanel.isConnected) boardJsonHydrate(historyPanel);
            });
          }
        }
      },
      onChoiceReset: function (card) {
        if (controller !== boardJsonCtrl || !card || !card.isConnected) return;
        boardChoiceResetNotice(card);
        queueDraft();
        boardJsonReconcileDirty = true;
      },
      replacePanelFrame: boardJsonReplaceFrame,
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
        try {
          if (controller !== boardJsonCtrl) return;
          boardJsonCount(result);
          if (result.status !== "fallback") {
            var section = boardJsonSection(topicName);
            boardJsonBindInserted(section, result.inserted);
            boardJsonRefresh(section, controller.topic(topicName));
          }
        } finally { finishRelease(); }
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
            if (typeof mod.patchEntryDerived !== "function" || typeof mod.boardUpdateFacts !== "function" || typeof mod.panelVersions !== "function" || typeof mod.boardOrderSlots !== "function" ||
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
    return "&board_json_v1=1" + (!withoutBoard && !boardJsonRejected && boardJsonCtrl.rev() ? "&board_json_rev=" + encodeURIComponent(boardJsonCtrl.rev()) : "");
  }
  function boardJsonDowngrade() {
    if (boardJsonActive) { boardMotionReset(); boardJsonStats.downgrades++; }
    boardJsonActive = false; boardJsonInput = null; boardJsonVisiblePanels = null; boardJsonRejected = false; boardJsonRetryPending = false; boardJsonReconcileDirty = false;
    boardJsonDirty.clear(); boardJsonOrderDirty = false;
    boardJsonShellRef = null; boardJsonAppliedShell = ""; boardJsonFramePending = Object.create(null);
    if (boardJsonCtrl) boardJsonCtrl.resetProjection();
  }
  function boardJsonReject() {
    boardJsonStats.rejections++;
    boardJsonRejected = true;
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
    boardJsonRejected = false; boardJsonActive = true;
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
    else result.removedTopics.forEach(function (name) { boardJsonDirty.add(name); });
    (snapshot ? result.topics : result.changedTopics).forEach(function (name) { boardJsonDirty.add(name); });
    if (old && !snapshot && !result.orderChanged && !result.removedTopics.length && !result.changedTopics.length && !shellChanged) {
      // Revision-only deltas share immutable captures, with no topic walk
      // and no prototype chain retaining prior transport inputs.
      var same = Object.defineProperties({}, Object.getOwnPropertyDescriptors(old));
      same.rev = boardJsonCtrl.rev(); same.initial = false; same.snapshot = restoring; same.forced = !!(old && old.forced);
      if (!restoring) boardMotionDelta(old, same);
      boardJsonInput = same;
      return same;
    }
    var topics = Object.create(null), order = boardJsonCtrl.order().slice(), afterHTML = "";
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
    var input = { boardJson: true, topics: topics, order: order, before: [], hashes: hashes, projections: projections, rev: boardJsonCtrl.rev(), shellHTML: boardJsonShell, initial: snapshot && !old, snapshot: restoring, forced: !snapshot && !!(old && old.forced) };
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
    if (!boardJsonCtrl.adopt(section)) return false;
    var after = boardJsonCtrl.topic(topicKey(section));
    boardJsonRefresh(section, after);
    return true;
  }
  // Whole-topic removal must wait for every editor in this section.
  function boardJsonEditorHeld(name, section) {
    if (window.WsBoardSelection?.activeIn(section) ||
        boardJsonModule.defaultIsProtected(section, boardJsonComposition.isComposing) ||
        boardJsonExternalProtection(section) || section.querySelector(".wb-csr-conflict")) return true;
    var a = doc.activeElement, popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    var target = popup && popup.isOpen() ? popup.currentTarget() : null;
    if ((target && target.topic === name) ||
        (window.WsTopicReply && window.WsTopicReply.isOpen() && window.WsTopicReply.activeTopic() === name) ||
        (a && section.contains(a) && editing())) return true;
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
  function boardJsonSection(name) {
    var preview = boardJsonPreviewTopic(name);
    if (preview) return preview;
    var cards = window.WsCards;
    if (cards && cards.pinnedTopic && cards.pinnedTopic(name)) {
      var pinned = cards.docked().find(function (n) { return topicKey(n) === name; });
      if (pinned?.isConnected) return pinned;
    }
    // Filtered sections are absent from the visible anchor index.
    var section = anchorNode("t:" + name);
    if (section && (section.isConnected === false || section.hasAttribute("data-overview-placeholder"))) section = null;
    return section || virtualFindTopic(name);
  }
