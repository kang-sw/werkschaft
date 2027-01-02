  function boardJsonReorder(el, order, membership, view) {
    var cards = window.WsCards;
    var slots = boardJsonModule.boardOrderSlots(el, order, cards.docked(), cards.toolbar());
    if (!slots) {
      // Membership changes may not be a permutation. Keep each shell and page root.
      var toolbar = cards.toolbar();
      var rest = Array.from(el.childNodes).filter(function (n) {
        return n !== toolbar && (n.nodeType !== 1 || (!n.hasAttribute("data-card") &&
          !n.hasAttribute("data-overview-placeholder") && topicKey(n) === null));
      });
      slots = order.map(boardJsonSection).filter(Boolean).concat(rest);
    }
    var overview = window.WsOverview;
    var live = overview && overview.previewNode ? overview.previewNode() : null;
    var placeholder = overview && overview.placeholderNode ? overview.placeholderNode() : null;
    var liveIndex = live && placeholder && live.isConnected && placeholder.isConnected ? slots.indexOf(placeholder) : -1;
    if (liveIndex >= 0) slots[liveIndex] = live;
    var plan = cards.weave(slots, !membership, order);
    if (live && placeholder?.isConnected) {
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
    if (view) boardOrderFreeze(el, plan, view);
    cards.settle(el, plan, !membership);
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
  function boardJsonHold(name, section) {
    boardPending[name] = window.WsBoardSelection?.activeIn(section) ? "selection" : "edit";
  }
  function boardJsonRemove(section) {
    if (section === boardJsonPreviewLive()) {
      window.WsOverview.placeholderNode()?.remove();
      window.WsOverview.onPreviewRemoved();
    }
    section.remove();
  }
  function boardJsonResetMembership(el) {
    window.wbHistory?.reset();
    virtualReset();
    var sections = new Set(q("section.topic[data-topic]", el));
    window.WsCards.docked().forEach(function (n) { if (topicKey(n) !== null) sections.add(n); });
    var live = boardJsonPreviewLive();
    if (live && topicKey(live) !== null) sections.add(live);
    sections.forEach(function (n) { boardJsonForget(topicKey(n)); boardJsonRemove(n); });
    q(".closed-page, template[data-history-topic]", el).forEach(function (n) { n.remove(); });
    boardSeen = {}; boardPaged = Object.create(null); boardLone = Object.create(null);
  }
  function boardJsonPresented(input, previous, order, view) {
    if (!Object.keys(boardPending).length && order === input.order) return input;
    var displayed = Object.create(input);
    displayed.order = order;
    displayed.topics = Object.defineProperties(Object.create(null), Object.getOwnPropertyDescriptors(input.topics));
    displayed.hashes = Object.assign(Object.create(null), input.hashes);
    displayed.projections = Object.assign(Object.create(null), input.projections);
    Object.keys(boardPending).concat(Array.from(view?.missing || [])).forEach(function (name) {
      var descriptor = previous?.topics && Object.getOwnPropertyDescriptor(previous.topics, name);
      if (descriptor) Object.defineProperty(displayed.topics, name, descriptor);
      else delete displayed.topics[name];
      displayed.hashes[name] = previous?.hashes?.[name] || descriptor?.value?.getAttribute("data-th");
      var prior = previous?.projections?.[name];
      displayed.projections[name] = boardPending[name] === "failed" ? prior : boardJsonCtrl.applied(name) || prior;
    });
    return displayed;
  }
  // A protected leaf may defer part of a projection. Compare only the
  // membership that the toolbar can actually read from the live section.
  function boardJsonFilterKey(section) {
    return (section.classList.contains("closed") ? "c" : "o") +
      (section.getAttribute("data-open-asks") === "true" ? "a" : "-") +
      (section.getAttribute("data-open-tickets") === "true" ? "t" : "-") +
      (section.getAttribute("data-state") || "");
  }
  // A close, a reopen or a first entry can move a topic among the cards, and
  // ends its hand move, even where the topic order stays the same. Read the
  // next opening tag only when the topic's own shell changed.
  function boardJsonReplaced(name, input, previous) {
    var next = input.projections?.[name], prior = previous?.projections?.[name];
    var ref = next?.nodes?.[next.root]?.ref;
    if (!ref || prior?.nodes?.[prior.root]?.ref === ref) return false;
    var section = boardJsonSection(name);
    if (!section || section.getAttribute("data-th") === input.hashes[name]) return false;
    var tag = /<section\b[^>]*>/.exec(boardJsonCtrl.topicShell(name) || "")?.[0];
    if (!tag) return false;
    // Walk whole attributes, so a topic name cannot pass for one.
    var attrs = Object.create(null);
    tag.replace(/\s([\w-]+)="([^"]*)"/g, function (_, name, value) { attrs[name] = value; });
    return /(^|\s)closed(\s|$)/.test(attrs.class || "") !== section.classList.contains("closed") ||
      ["data-order-seq", "data-order-at"].some(function (attr) { return (attrs[attr] ?? null) !== section.getAttribute(attr); });
  }
  function boardJsonTopicMayTransferPanel(name, input, previous) {
    var next = input && input.projections && input.projections[name];
    if (!next) return false;
    if (boardJsonRetryPending || boardPending[name]) return true;
    var prior = previous && previous.projections && previous.projections[name];
    if (!prior || !prior.entries || !next.entries) return true;
    var nextEntries = next.entries, prevEntries = prior.entries;
    for (var key in nextEntries) {
      var fact = nextEntries[key];
      if (!fact || !fact.panel || fact.historical) continue;
      var prevPanel = prevEntries[fact.panel];
      if (!prevPanel || prevPanel.node !== fact.node) return true;
    }
    return false;
  }
  function boardJsonCaptureVisiblePanels(changes, reset, input, previous) {
    if (reset || !doc || doc.hidden || !changes || !changes.size) return null;
    var col = typeof $ === "function" ? $("bcol") : null;
    var board = typeof region === "function" ? region("board") : null;
    if (!col || !board || typeof boardReadingBand !== "function" || typeof col.getBoundingClientRect !== "function") return null;
    var ovHolding = !!(typeof window !== "undefined" && window.WsOverview && window.WsOverview.holding && window.WsOverview.holding());
    var ovPreview = ovHolding && window.WsOverview.previewNode ? window.WsOverview.previewNode() : null;
    var freeCanvas = typeof BoardViewport !== "undefined" && BoardViewport && typeof BoardViewport.free === "function" && BoardViewport.free();
    var candidates = [];
    changes.forEach(function (name) {
      if (input && !boardJsonTopicMayTransferPanel(name, input, previous)) return;
      var section = boardJsonSection(name);
      if (!section || !section.isConnected || section.hidden ||
          section.hasAttribute("data-state-filtered") || section.hasAttribute("data-wb-offwindow") ||
          section.hasAttribute("data-wb-virtual") || section.classList.contains("wb-collapsed")) return;
      if (ovHolding && section !== ovPreview) return;
      // Omit slots so free-canvas isNear checks mounted.has(section) rather
      // than readingIndex() +/- 0, which would drop other viewport-visible topics.
      // Docked cards and Quick Look previews are released from mounted, so apply
      // the free-canvas mounted fast-path only to sections inside #r-board.
      if (freeCanvas && board.contains(section) && !section.hasAttribute("data-has-panel-max") &&
          typeof BoardViewport.isNear === "function" && !BoardViewport.isNear(section)) return;
      if (!section.querySelectorAll) return;
      var openPanels = section.querySelectorAll("div.entry-panel[id][data-open]");
      if (openPanels && openPanels.length) candidates.push({ section: section, panels: openPanels });
    });
    if (!candidates.length) return null;
    function measure() {
      var set = new WeakSet(), bands = new Map();
      var main = col.closest && col.closest(".dgrid.board") ? (doc.scrollingElement || doc.documentElement) : col;
      for (var i = 0; i < candidates.length; i++) {
        var cand = candidates[i], section = cand.section, openPanels = cand.panels;
        var box = board.contains(section)
          ? main
          : (section === ovPreview || section.hasAttribute("data-overview-live"))
            ? ((section.closest && section.closest(".overview-preview-stage")) || section.parentElement || main)
            : section.querySelector(":scope > .gal-pbody");
        for (var j = 0; j < openPanels.length; j++) {
          var panel = openPanels[j];
          if (panel.hasAttribute("data-max")) { set.add(panel); continue; }
          if (!box) continue;
          if (!bands.has(box)) bands.set(box, boardReadingBand(box));
          var b = bands.get(box);
          if (!b || b.bot <= b.top || b.right <= b.left) continue;
          if (typeof panel.getBoundingClientRect !== "function") continue;
          var r = panel.getBoundingClientRect();
          if (r && r.height > 0 && r.bottom > b.top && r.top < b.bot) set.add(panel);
        }
      }
      return set;
    }
    var scheduler = typeof window !== "undefined" && window.wsLayoutScheduler;
    if (scheduler && typeof scheduler.phase === "function") {
      var phase = scheduler.phase();
      if (phase === "write") return null;
      if (!phase && typeof wsReadPhase === "function" && typeof boardFlushCapture === "function") {
        var measured = false, result = null;
        boardFlushCapture(wsReadPhase(function () { result = measure(); measured = true; }), function () { return measured; });
        return result;
      }
    }
    return measure();
  }
  function boardJsonPrepare(hash, input, still, blocked, reconcileOrder) {
    if (!boardJsonActive || !input?.boardJson) return null;
    if (input !== boardJsonInput) {
      boardJsonStats.slowReasons.coalesced++;
      var skip = function () { return "coalesced"; };
      skip.dispose = function () {};
      return skip;
    }
    var el = region("board"), previous = boardRendered;
    var changes = new Set(boardJsonDirty), pending = previous?.presentation;
    pending?.paged.forEach(function (name) { if (input.hashes[name]) changes.add(name); });
    pending?.missing.forEach(function (name) { changes.add(name); });
    pending?.folds.forEach(function (name) { changes.add(name); });
    Object.keys(boardPending).forEach(function (name) { changes.add(name); });
    var priorOrder = previous?.order || input.order;
    if (!previous && boardJsonOrderDirty) {
      priorOrder = Array.from(el.children, topicKey).filter(function (name) { return name !== null; });
    }
    if (boardJsonOrderDirty) priorOrder.forEach(function (name) {
      if (!input.hashes[name]) changes.add(name);
    });
    var reorder = pending?.reorder || !!pending?.paged.size || priorOrder.length !== input.order.length || (boardJsonOrderDirty &&
      input.order.some(function (name, i) { return name !== priorOrder[i]; }));
    if (!reorder) reorder = Array.from(changes).some(function (name) { return boardJsonReplaced(name, input, previous); });
    var shell = boardJsonAppliedShell;
    if (previous && !previous.boardJson) {
      shell = (previous.before || []).concat(previous.after || []).filter(function (n) {
        return n.nodeType === 1 && n.matches("template[data-history-images], template[data-history-topic], button.closed-more, .reply");
      }).map(function (n) { return n.outerHTML; }).join("");
    }
    var shellChanged = shell !== input.shellHTML;
    var marker = shellChanged && input.shellHTML.includes("data-board-incarnation") &&
      frag(input.shellHTML).querySelector("template[data-history-images][data-board-incarnation]");
    var incarnation = marker && marker.getAttribute("data-board-incarnation");
    var reset = marker && root.hasAttribute("data-board-incarnation") && root.getAttribute("data-board-incarnation") !== incarnation;
    var change = boardJsonUpdate(hash, input);
    // Capture before any membership, fold, shell or deferred-leaf writes.
    var layout = change.layout || shellChanged || reorder || boardJsonReconcileDirty ||
      Object.values(boardPending).some(function (reason) { return reason !== "failed"; });
    if (!layout && (!previous?.projections || input.forced || input.snapshot)) changes.forEach(function (name) {
      if (!layout && (input.forced || boardJsonSection(name)?.getAttribute("data-th") !== input.hashes[name])) layout = true;
    });
    var closing = !!pending || Array.from(changes).some(function (name) {
      return input.projections?.[name]?.closed && !previous?.projections?.[name]?.closed;
    });
    if (closing) layout = true;
    var needView = !reset && (closing || reorder || shellChanged);
    var needPanels = !reset && !doc.hidden && changes.size > 0 &&
      Array.from(changes).some(function (name) { return boardJsonTopicMayTransferPanel(name, input, previous); });
    var view = null, visiblePanels = null, token = null;
    var prepSched = typeof window !== "undefined" && window.wsLayoutScheduler;
    if ((needView || (needPanels && layout)) && prepSched && typeof prepSched.phase === "function" && !prepSched.phase() &&
        typeof wsReadPhase === "function" && typeof boardFlushCapture === "function") {
      var capDone = false;
      boardFlushCapture(wsReadPhase(function () {
        if (needView) view = boardPresentation();
        if (needPanels) visiblePanels = boardJsonCaptureVisiblePanels(changes, reset, input, previous);
        if (layout) token = BoardScroll.beginUpdate("board");
        capDone = true;
      }), function () { return capDone; });
      if (!capDone) {
        if (needView) view = boardPresentation();
        visiblePanels = null;
        if (layout) token = BoardScroll.beginUpdate("board");
      }
    } else {
      view = needView ? boardPresentation() : null;
      visiblePanels = needPanels ? boardJsonCaptureVisiblePanels(changes, reset, input, previous) : null;
      token = layout ? BoardScroll.beginUpdate("board") : null;
    }
    if (reconcileOrder && view) view.reconcileOrder = true;
    var done = false;
    function finish() {
      if (done) return;
      done = true;
      if (boardJsonVisiblePanels === visiblePanels) boardJsonVisiblePanels = null;
      visiblePanels = null;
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
        boardJsonVisiblePanels = visiblePanels;
        patch();
        if (token) {
          token.arrivals = fresh ? change.arrivals : 0;
        }
      } finally { boardJsonVisiblePanels = null; finish(); boardMotionPrune(); }
      if (fresh && !still && !input.snapshot) boardMotionPlay(change, input);
      return true;
    }
    apply.dispose = finish;
    return apply;

    function patch() {
      var mutations = 0, insertedTotal = 0, added = [], removed = false;
      var order = input.order;
      if (reset) {
        boardJsonResetMembership(el);
        previous = null; blocked = null; reorder = true;
        changes = new Set(order);
        shell = Array.from(el.children).filter(function (n) {
          return n.matches("template[data-history-images], button.closed-more, .reply");
        }).map(function (n) { return n.outerHTML; }).join("");
      }
      if (marker) root.setAttribute("data-board-incarnation", incarnation);
      var forced = input.forced;
      input.forced = false;
      var countsChanged = false, virtualItemsChanged = false;
      var anyHistoryChanged = false, anyItemsChanged = false;
      boardLatest = { hash: hash, html: input };
      boardImmediate = Object.create(null);
      boardAdmitUserCloses(input.topics);
      Object.keys(boardOwn).forEach(function (key) { delete boardOwn[key]; });
      boardPending = Object.create(null);
      if (boardJsonRetryPending) {
        boardJsonRetryPending = false; boardJsonStats.retries++;
        // patchTopic retries deferred leaves against the latest projection.
      }
      var perTopic = boardJsonOverviewHolding();
      var previewTouched = false;
      var pages = null, more = null;
      if (reorder || shellChanged) {
        boardSwapGen++;
        pages = el.querySelector(":scope > .closed-page");
        if (pages) {
          more = frag(input.shellHTML).querySelector("button.closed-more");
          if (view) boardOrderPages(view, q(":scope > .closed-page", el));
        }
      }
      var pageStart;
      var insertAt;
      changes.forEach(function (name) {
        var section = reset ? null : boardJsonSection(name);
        var absent = !input.hashes[name];
        if (blocked?.has(name)) boardPending[name] = "failed";
        else if (absent && section && boardJsonEditorHeld(name, section)) boardJsonHold(name, section);
        if (boardPending[name] || (absent && section && view && boardOrderRetain(view, name, section))) {
          if (absent && section) {
            if (order === input.order) order = order.slice();
            order.splice(Math.max(0, priorOrder.indexOf(name)), 0, name);
          } else if (!section) order = order.filter(function (key) { return key !== name; });
          return;
        }
        if (absent) {
          if (!section) return;
          // A newly closed topic can push the oldest capped section into
          // the fetched prefix. Keep that same node and its logical slot.
          if (pages && more && section.classList.contains("closed")) {
            var slot = section === boardJsonPreviewLive() ? window.WsOverview.placeholderNode() : section;
            if (window.WsCards.isDocked(section)) {
              slot = doc.createElement("span"); slot.className = "closed-slot"; slot.hidden = true;
              slot.setAttribute("data-slot", name);
            }
            if (!pageStart || pageStart.parentNode !== pages) pageStart = pages.firstChild;
            if (pages.moveBefore && slot.isConnected) pages.moveBefore(slot, pageStart);
            else pages.insertBefore(slot, pageStart);
          } else {
            boardJsonRemove(section);
            virtualDropCollapsed(name);
          }
          boardJsonForget(name);
          delete boardSeen["t:" + name];
          removed = true; reorder = true; mutations++;
          return;
        }
        var mounting = !section;
        if (mounting) {
          // Parse only this addition. Leave the transport's lazy DOM view cold.
          section = frag(boardJsonCtrl.assembleTopic(name)).firstElementChild;
          if (insertAt === undefined) {
            // Even the temporary mount must stay outside the reading block.
            // A lazy history template can sit between two visible sections.
            insertAt = el.querySelector(":scope > section.topic[data-topic], :scope > template, :scope > .reply, :scope > .closed-page, :scope > .closed-more");
          }
          el.insertBefore(section, insertAt);
          added.push(section);
          reorder = true; mutations++; insertedTotal++;
        } else if (pages && !view?.paged.has(name)) {
          var promoted = section === boardJsonPreviewLive() ? window.WsOverview.placeholderNode() : section;
          if (promoted?.closest(".closed-page")) {
            if (el.moveBefore) el.moveBefore(promoted, pages);
            else el.insertBefore(promoted, pages);
            reorder = true;
          }
          delete boardLone[name]; delete boardPaged[name];
        }
        if (!mounting && view) {
          boardOrderClose(view, name, section, !!input.projections?.[name]?.closed, function () {
            if (!boardJsonEditorHeld(name, section)) return false;
            boardJsonHold(name, section);
            return true;
          });
        }
        var previewSection = perTopic && boardJsonPreviewTopic(name) === section;
        if (section.hasAttribute("data-wb-virtual")) {
          // The placeholder still proves its unchanged canonical bytes. Leave
          // its detached history and frame lifecycle with the virtual store.
          if (section.getAttribute("data-th") === input.hashes[name]) { boardSeen["t:" + name] = input.hashes[name]; return; }
          var virtualKey = boardJsonFilterKey(section);
          var prior = previous?.projections?.[name];
          var inc = prior && boardJsonCtrl.virtualHeader(section, prior);
          var head = section.querySelector(":scope > .tophead");
          if (head && (boardJsonExternalProtection(head) || boardJsonModule.defaultIsProtected(head, boardJsonComposition.isComposing))) {
            boardJsonHold(name, section);
            boardJsonStats.deferred++; return;
          }
          var stashed = inc && virtualStashUpdate(section, inc, true);
          if (!stashed && anchorSized.bounded && !virtualIsNearNode(section)) {
            // Even an unchanged ask is a new node after a full stash.
            var hadItems = virtualHasAskItem(section);
            stashed = virtualStashUpdate(section, frag(boardJsonCtrl.assembleTopic(name)).firstElementChild);
            if (stashed && (hadItems || virtualHasAskItem(section))) virtualItemsChanged = true;
          }
          if (stashed) {
            if (virtualKey !== boardJsonFilterKey(section)) countsChanged = true;
            boardSeen["t:" + name] = input.hashes[name];
            boardJsonStats.patched++; boardJsonStats.mutations++;
            if (previewSection) previewTouched = true;
            return;
          }
          // A near cold stub cannot hydrate the previous body. Seed its
          // normal bounded cache from the accepted revision before hydration.
          var rec = virtualStore.get(name);
          if (!boardBodyCache.has(name) && !rec?.children && !rec?.stashed && !section.querySelector(".wb-asks")) {
            var html = boardJsonCtrl.assembleTopic(name), full = frag(html).firstElementChild;
            if (virtualStashUpdate(section, full, true)) {
              if (virtualKey !== boardJsonFilterKey(section)) countsChanged = true;
              virtualInstallStub(name, full, { html: html, revision: input.hashes[name] });
              section.removeAttribute("data-wb-stub");
            }
          }
          if (!virtualHydrate(section, { immediate: true })) {
            if (section.getAttribute("data-th") === input.hashes[name]) boardSeen["t:" + name] = input.hashes[name];
            else boardJsonHold(name, section);
            return;
          }
          if (virtualHasAskItem(section)) virtualItemsChanged = true;
        }
        if ((!forced || mounting) && boardJsonCtrl.adopt(section)) {
          boardJsonStats.adopted++; boardSeen["t:" + name] = input.hashes[name]; return;
        }
        var before = boardJsonCtrl.applied(name), after = boardJsonCtrl.topic(name);
        var historyChanged = boardJsonModule.historyOrderChanged(before, after);
        var keyBefore = boardJsonFilterKey(section);
        var result = boardJsonCtrl.patchTopic(section, name);
        if (keyBefore !== boardJsonFilterKey(section)) countsChanged = true;
        boardJsonCount(result);
        mutations += result.mutations;
        insertedTotal += result.inserted.length;
        if (result.status === "fallback") {
          // A retained notice owns the exact mounted controls until its
          // explicit copy/discard. Other failures use the bounded resync.
          if (boardJsonEditorHeld(name, section)) { boardJsonHold(name, section); return; }
          throw new Error("Board projection could not locate a keyed surface");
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
        boardJsonRefresh(section, after);
        boardSeen["t:" + name] = section.getAttribute("data-th");
        if (result.status === "deferred") boardJsonHold(name, section);
      });
      if (pages && more) {
        q(".closed-slot[data-slot]", pages).forEach(function (slot) {
          if (input.hashes[slot.getAttribute("data-slot")]) slot.remove();
        });
      } else if (pages && !view?.paged.size) {
        q(":scope > .closed-page", el).forEach(function (page) { page.remove(); });
      }
      if ((shellChanged || pages) && !boardJsonModule.patchBoardShell(el, shell, input.shellHTML, boardJsonHydrate,
          function (n) { return wsT("js.wb.closed.showmore", n); }, pages ? boardLone : undefined)) {
        throw new Error("Unknown board shell root");
      }
      if (reorder) {
        var slots = view?.paged.size ? order.filter(function (name) { return !view.paged.has(name); }) : order;
        boardJsonReorder(el, slots, removed || added.length || reset, view);
      }
      boardRendered = boardJsonPresented(input, previous, order, view);
      if (view) {
        if (boardRendered === input && (view.watch.size || view.folds.size)) boardRendered = Object.create(input);
        boardOrderFinish(view, boardRendered);
      }
      added.forEach(function (section) {
        bandBoard(section); boardJsonHydrate(section); vpBindSec(section);
        window.WsCards.decorate(section);
        boardJsonRefresh(section, boardJsonCtrl.topic(topicKey(section)));
        virtualRefreshTopic(section);
      });
      if (removed || added.length || reset) {
        window.wbHistory?.sweep?.();
        virtualPrune();
      }
      if (shellChanged) window.wbHistory?.refreshImages?.(doc);
      if (el.getAttribute("data-h") !== hash) el.setAttribute("data-h", hash);
      var framePending = Object.keys(boardJsonFramePending).length > 0;
      var reconcileDirty = boardJsonReconcileDirty;
      // Keep revision-only events out of the global form and frame passes.
      if (insertedTotal || removed || reconcileDirty || shellChanged || framePending) {
        indexFrames();
      }
      var rebind = shellChanged || removed || added.length || reconcileDirty || anyItemsChanged;
      if (mutations || rebind || virtualItemsChanged || framePending) {
        bindCapsuleNotes();
        // wbForm already rescans the pills. Virtual stashes bound their own
        // controls, so only refresh the item cache after sent marks settle.
        applySent(true);
        if (rebind && window.wbForm) window.wbForm();
        else if (virtualItemsChanged || rebind) window.wbPill?.refresh?.();
        syncChips();
        if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
        boardJsonReconcileDirty = false;
      }
      if (countsChanged || removed || added.length || shellChanged || reconcileDirty) window.WsCards.syncTopicCounts();
      boardJsonFramePending = Object.create(null);
      if (shellChanged || removed || reconcileDirty || anyHistoryChanged || anyItemsChanged || insertedTotal) window.wbPill?.update?.();
      window.wbHistory?.retryEntries?.();
      boardJsonDirty.clear(); boardJsonOrderDirty = false;
      boardJsonAppliedShell = input.shellHTML;
      boardApplied();
      if (perTopic) {
        var ov = window.WsOverview;
        var liveNow = ov && ov.previewNode ? ov.previewNode() : null;
        if (liveNow && liveNow.isConnected && previewTouched && ov && ov.syncPlaceholder) ov.syncPlaceholder(liveNow, true);
        if (ov && typeof ov.refresh === "function") ov.refresh();
      }
    }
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
    if (!boardJsonActive || !boardJsonInput || boardJsonRetryPending || (!Object.values(boardPending).some(function (reason) { return reason !== "failed"; }) && !boardJsonReconcileDirty) || pageHidden()) return;
    if (event && event.type === "wb:note-change") {
      var detail = event.detail;
      if (detail && (detail.reason === "input" || (detail.topic && !boardPending[detail.topic]))) return;
    } else if (event && !boardJsonEditorTarget(event.target)) return;
    boardJsonRetryPending = true;
    queueRegionApply({ name: "board", hash: boardJsonInput.rev, html: boardJsonInput });
  }
  function boardJsonSelectionChanged() {
    if (!boardJsonActive) return;
    window.wbHistory?.retryEntries?.();
    if (Object.values(boardPending).includes("selection")) boardJsonRetry();
  }
  doc.addEventListener("selectionchange", boardJsonSelectionChanged);
  doc.addEventListener("pointerup", boardJsonSelectionChanged, true);
  doc.addEventListener("focusout", boardJsonRetry);
  doc.addEventListener("compositionend", boardJsonRetry);
  doc.addEventListener("change", boardJsonRetry);
  doc.addEventListener("input", boardJsonRetry);
  doc.addEventListener("wb:note-change", boardJsonRetry);
  onSessionReset(function () { boardMotionReset(); boardJsonDowngrade(); if (boardJsonModule) boardJsonCreate(); });
