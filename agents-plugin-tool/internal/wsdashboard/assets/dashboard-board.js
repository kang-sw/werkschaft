  // --- board morph: unchanged topics keep their nodes -------------------------
  // Each topic section carries data-topic, its name. A board swap keeps a
  // topic's section, and with it the body frame (no reload, no second
  // mermaid load, no second image relay), when the section's incoming HTML
  // equals the HTML it last arrived with (boardSeen). The comparison is
  // never against the live DOM, which the page changes after a swap (times,
  // sent marks, answers, frame themes and heights). Everything else the
  // board holds (the closed-topic control, the reply bar) is replaced. The
  // initial record is the board as served, read before anything changes it.
  // The server stamps each section with data-th, a hash of its rendered
  // bytes (TopicHTML, render.go), compared in place of the HTML (topicSeen).
  var boardSeen = {}, boardRendered = null, boardLatest = null, boardPending = Object.create(null);
  var boardOwn = Object.create(null), boardImmediate = Object.create(null), boardAfterApply = [];
  var boardReleaseFrame = null;
  var swapDotFrame = 0, swapDotTimer = 0, swapDotPending = Object.create(null);
  function flushSwapDots() {
    swapDotFrame = 0;
    swapDotTimer = 0;
    var tabs = Object.keys(swapDotPending);
    swapDotPending = Object.create(null);
    for (var i = 0; i < tabs.length; i++) {
      var t = tabs[i];
      if (!tabShown(t)) {
        var dot = tabDot(t);
        if (dot) dot.classList.add("on");
      }
      if (t === "convo") {
        var cVis = typeof convoVisible === "function" ? convoVisible() : (typeof paneShown === "function" ? paneShown("convo") : visible(convo));
        // The main dot: Page 0 is out of view (a user tab, or the one-column board).
        if (!cVis && ctabDot()) ctabDot().classList.add("on");
      }
    }
  }
  function queueSwapDot(tab) {
    swapDotPending[tab] = true;
    if (swapDotFrame || swapDotTimer) return;
    var hidden = (typeof pageHidden === "function" ? pageHidden() : !!(doc && doc.hidden)) || typeof requestAnimationFrame !== "function";
    if (hidden) swapDotTimer = setTimeout(flushSwapDots, 0);
    else swapDotFrame = requestAnimationFrame(flushSwapDots);
  }
  // boardLone names the closed topics a jump installed ahead of the show-more
  // cursor (loadClosedTopic): the pages below keep them without counting them.
  var boardPaged = Object.create(null), boardLone = Object.create(null), boardSwapGen = 0;
  var boardReturnTimer = 0, boardReturnFresh = false;
  function topicKey(n) {
    return n.nodeType === 1 && n.tagName === "SECTION" && n.classList.contains("topic") && n.hasAttribute("data-topic") ? n.getAttribute("data-topic") : null;
  }
  function topicSeen(n) {
    return n.getAttribute("data-th") || n.outerHTML;
  }
  // boardSeed takes the board as served: at the page load, and again for
  // the board a swap writes in (bindSession, dashboard-session-reset.js).
  function boardSeed(input) {
    var b = region("board");
    if (b) {
      boardRendered = input === undefined ? boardInputFull(b.innerHTML) : input;
      boardLatest = { hash: b.getAttribute("data-h"), html: boardRendered };
      Array.prototype.forEach.call(b.children, function (n) { var k = topicKey(n); if (k !== null) boardSeen["t:" + k] = topicSeen(n); });
    }
  }
  boardSeed();
  // A hold flip's echo re-renders its topic with only the hold markers changed
  // (pill.js holdOnly): when the live section shows the previous input, it
  // takes the new markers in place rather than being replaced, which would
  // reload its frames and lay the free canvas out around a half-built card.
  function holdEcho(old, prev, n) {
    var p = window.wbPill;
    if (!prev || !p || !p.holdOnly || old.hasAttribute("data-wb-virtual") || boardSeen["t:" + topicKey(old)] !== topicSeen(prev) || !p.holdOnly(prev, n)) return false;
    p.adoptHolds(old, n);
    old.setAttribute("data-th", n.getAttribute("data-th"));
    return true;
  }
  // morphBoard applies a board region event to el and returns the element
  // nodes it inserted, in order, for the caller to prepare.
  function morphBoard(el, html, prev) {
    boardSwapGen++;
    var seen = {}, want = [], ins = [], live = {}, liveClosed = [], pages = [], more = null, grafts = [], changed = [];
    var lazyLive = new Map();
    var prevTopics = prev && typeof prev !== "string" ? prev.topics : null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("board", "morphBoard") : null;
    try {
    var docked = window.WsCards.docked();
    var ovLive = window.WsOverview && window.WsOverview.previewNode ? window.WsOverview.previewNode() : null;
    var ovPh = window.WsOverview && window.WsOverview.placeholderNode ? window.WsOverview.placeholderNode() : null;
    var ovTopic = ovLive && ovPh && ovPh.parentNode ? topicKey(ovLive) : null;
    var ovSeen = false;
    Array.prototype.forEach.call(el.children, function (n) {
      var k = topicKey(n);
      if (n.tagName === "TEMPLATE" && n.hasAttribute("data-history-topic") && n.hasAttribute("data-lazy")) lazyLive.set(n.getAttribute("data-history-topic"), n);
      if (k !== null) { live["t:" + k] = n; if (n.classList.contains("closed")) liveClosed.push(n); }
      else if (n.classList.contains("closed-page")) pages.push(n);
    });
    // The docked topics (cards.js) stand in the gallery's panes, on every
    // page. A closed one the last board showed counts as the board's own
    // closed topic for the pages below (pinShift).
    var pinShift = [];
    docked.forEach(function (n) {
      var k = topicKey(n);
      if (k === null) return;
      live["t:" + k] = n;
      if (n.classList.contains("closed") && boardSeen["t:" + k] !== undefined) pinShift.push(n);
    });
    if (ovTopic !== null) live["t:" + ovTopic] = ovLive;
    var view = html.view;
    if (view && pages.length) boardOrderPages(view, pages, live);
    boardNodes(html, live).forEach(function (n) {
      var k = topicKey(n);
      if (k === null) {
        var retained = n.nodeType === 1 && n.tagName === "TEMPLATE" && n.hasAttribute("data-lazy") && lazyLive.get(n.getAttribute("data-history-topic"));
        if (retained && retained.attributes.length === n.attributes.length && Array.prototype.every.call(n.attributes, function (a) { return retained.getAttribute(a.name) === a.value; })) {
          want.push(retained);
          lazyLive.delete(n.getAttribute("data-history-topic"));
          return;
        }
        want.push(n);
        if (n.nodeType !== 1) return;
        ins.push(n);
        if (n.matches("button.closed-more[data-closed-next]")) more = n;
        return;
      }
      var h = topicSeen(n), key = "t:" + k;
      if (view && live[key]) boardOrderClose(view, k, live[key], n.classList.contains("closed"), function () {
        if (!view.holds[k]) return false;
        boardPending[k] = view.holds[k];
        return true;
      });
      if (ovTopic !== null && k === ovTopic) {
        ovSeen = true;
        seen[key] = boardSeen[key];
        // Claim and order using the live identity and timestamp, then substitute
        // the inert placeholder in the resolved plan below.
        want.push(ovLive);
        return;
      }
      seen[key] = h;
      // Clear saved defaults once, after the last visible open disclosure leaves.
      var newlyClosed = !!(live[key] && n.classList.contains("closed") && !live[key].classList.contains("closed"));
      if (newlyClosed && !view?.folds.has(k)) { forgetOpen(live[key]); forgetOpen(n); }
      if (live[key] && (boardSeen[key] === h || holdEcho(live[key], prevTopics && prevTopics[k], n))) { want.push(live[key]); delete live[key]; }
      else if (live[key] && live[key].hasAttribute("data-wb-virtual") && !window.WsCards.isDocked(live[key]) && typeof virtualStashUpdate === "function" && virtualStashUpdate(live[key], n)) {
        want.push(live[key]); delete live[key];
      } else {
        if (live[key] && live[key].hasAttribute("data-wb-virtual")) {
          var taken = typeof virtualTakeCollapsed === "function" ? virtualTakeCollapsed(k) : null;
          if (!taken && typeof virtualDropCollapsed === "function") virtualDropCollapsed(k);
          if (taken) {
            if (newlyClosed && !view?.folds.has(k)) {
              if (typeof virtualForgetClosedMeta === "function") {
                virtualForgetClosedMeta(taken);
              } else {
                if (taken.stashed) forgetOpen(taken.stashed);
                if (taken.children) taken.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
              }
              var keptOpen = Array.isArray(taken.openDetails) ? taken.openDetails.filter(function (x) {
                if (!x || !x.open) return false;
                if (typeof virtualIsSessionOpenedPanel === "function") return virtualIsSessionOpenedPanel(x);
                var isRecPanel = !!(x.panel || (x.key && x.key.indexOf("entry:") === 0) || /^p[1-9][0-9]*$/.test(x.id || ""));
                var rk = /^p[1-9][0-9]*$/.test(x.id || "") ? "panel:" + x.id : (x.key || "");
                return !!(isRecPanel && rk && typeof openState === "object" && openState && openState["k:" + rk] === true);
              }) : [];
              taken.openDetails = keptOpen.length ? keptOpen : null;
            }
            n.__wbVirtualTaken = taken;
          }
        }
        // A docked topic's live section wraps its body (cards.js wrap): the
        // incoming one takes the same wrapper first, so the graft's paths
        // match and its body frame stays live.
        if (live[key] && window.WsCards.isDocked(live[key])) window.WsCards.wrap(n);
        var g = live[key] && frameGraftable(live[key], n);
        if (live[key]) g = boardSheetGraftable(live[key], n, g) || g;
        if (g) grafts.push(g);
        if (live[key]) changed.push({ old: live[key], n: n, g: g });
        want.push(n); ins.push(n);
      }
    });
    boardSeen = seen;
    Object.keys(boardLone).forEach(function (name) { if (seen["t:" + name]) delete boardLone[name]; });
    // A new close pushes the oldest capped topic to the fetched prefix.
    // Count docked slots there and promote fetched topics once offscreen.
    // A visible page stays even if this snapshot no longer has a cursor.
    if (pages.length && more) {
      var shown = {}, shifted = liveClosed.filter(function (n) { return !seen["t:" + topicKey(n)]; });
      var count = shifted.filter(function (n) { return !boardLone[topicKey(n)]; }).length;
      var slots = pinShift.filter(function (n) { return !seen["t:" + topicKey(n)]; });
      count += slots.length;
      Object.keys(seen).forEach(function (key) { shown[key] = true; });
      shifted.concat(slots).forEach(function (n) { shown["t:" + topicKey(n)] = true; });
      pages.forEach(function (p) {
        q(".closed-page > section.topic[data-topic], .closed-page > .closed-slot[data-slot]", p).forEach(function (t) {
          var name = t.getAttribute("data-topic") || t.getAttribute("data-slot"), key = "t:" + name;
          if (view?.paged.has(name)) return;
          if (shown[key]) t.parentNode.removeChild(t);
          else { shown[key] = true; if (!boardLone[name]) count++; }
        });
      });
      var anchor = pages[0].firstChild;
      shifted.forEach(function (n) { pages[0].insertBefore(n, anchor); });
      slots.forEach(function (n) {
        var s = doc.createElement("span");
        s.className = "closed-slot";
        s.hidden = true;
        s.setAttribute("data-slot", topicKey(n));
        pages[0].insertBefore(s, anchor);
      });
      var tail = q("button.closed-more[data-closed-next]", pages[pages.length - 1]).pop();
      // Pages holding only jumped-to topics carry no control of their own:
      // the board's stays after them while topics remain.
      var left = Math.max(0, (+more.getAttribute("data-closed-more") || 0) - count), own = !tail && left > 0;
      if (own) tail = more;
      if (tail) {
        tail.setAttribute("data-closed-next", String(+more.getAttribute("data-closed-next") + count));
        tail.setAttribute("data-closed-more", String(left));
        if (own && count && window.wsT) tail.textContent = window.wsT("js.wb.closed.showmore", left);
      }
      want.splice.apply(want, [want.indexOf(more), own ? 0 : 1].concat(pages));
      if (!own) ins.splice(ins.indexOf(more), 1);
    } else if (view?.paged.size) want.push.apply(want, pages);
    // The page's own cards (cards.js) stand among the topics: they are
    // woven into the wanted nodes at their places, and the board settles
    // around them. Stale nodes go first, so the kept ones that stay in
    // order are never moved (moving a frame reloads it), and a card is
    // never moved at all. A changed topic whose old section stays in place
    // keeps that section and its body frame (frameGraft); where the browser
    // has Element.moveBefore, a kept node moves without reloading its
    // frames, so every changed topic keeps its old section (frameGrafts).
    // The docked topics go to their panes, where an update moves none of
    // them, so a changed one whose old section stands there keeps it, the
    // wrapper (.gal-pbody) its graft target.
    var plan = window.WsCards.weave(want);
    if (ovLive && ovPh && ovPh.isConnected) {
      var ovIdx = plan.board.indexOf(ovLive);
      if (ovIdx >= 0) {
        var phDup = plan.board.indexOf(ovPh);
        if (phDup >= 0 && phDup !== ovIdx) { plan.board.splice(phDup, 1); if (phDup < ovIdx) ovIdx--; }
        plan.board[ovIdx] = ovPh;
      }
    }
    var woven = plan.board;
    // A changed topic's unchanged entry frames are kept, moved aside before
    // the grafts and the settle would detach them (frameKeep), and moved
    // into their placeholders' places once the board has settled (frameKept).
    var reuse = frameKeep(changed);
    var pinGrafts = grafts.filter(function (g) { return plan.pins.indexOf(g.n) >= 0 && window.WsCards.isDocked(g.old); });
    frameGrafts(el, woven, grafts.filter(function (g) { return plan.pins.indexOf(g.n) < 0; })).concat(pinGrafts).forEach(function (g) {
      if (g.sheet) boardSheetGraft(g); else frameGraft(g);
      var list = woven.indexOf(g.n) >= 0 ? woven : plan.pins;
      list[list.indexOf(g.n)] = g.old;
      ins[ins.indexOf(g.n)] = g.old;
    });
    changed.forEach(function (c) {
      if (ins.indexOf(c.n) < 0) return;
      keepTopicHead(c.old, c.n);
      if (view?.visible.has(topicKey(c.old))) boardOrderMorph(c, plan, ins);
    });
    if (view?.paged.size) plan.board = plan.board.filter(function (n) { return !view.paged.has(topicKey(n)); });
    if (view) boardOrderFreeze(el, plan, view);
    window.WsCards.settle(el, plan);
    if (typeof boardMotionPrune === "function") boardMotionPrune();
    frameKept(reuse);
    // Fetched older pages are absent from the capped server snapshot.
    if (ovPh && el.contains(ovPh) && ovPh.closest(".closed-page")) ovSeen = true;
    if (ovTopic !== null && !ovSeen && window.WsOverview && window.WsOverview.onPreviewRemoved) window.WsOverview.onPreviewRemoved();
    if (typeof virtualPrune === "function") {
      // A graft changes the subtree while preserving its section identity.
      ins.forEach(virtualRefreshTopic);
      virtualPrune();
    }
    return ins;
    } finally {
      if (jTok) WsJank.end(jTok, { count: ins.length });
    }
  }
  // A board transaction owns its input even if preparation fails before
  // boardLatest changes. In a stream batch only prepare here, then run the
  // write (or recovery from a failed prepare) in the original region slot.
  function boardSwapIsolated(hash, input, still, explicit, options) {
    var el = region("board"), batch = options?.batch, forced = options?.forced;
    if (!el) return;
    var before = {
      hash: el.getAttribute("data-h"), latest: boardLatest, rendered: boardRendered,
      pending: boardPending, seen: boardSeen, immediate: boardImmediate,
      scope: boardOwn, own: Object.assign(Object.create(null), boardOwn),
      closes: new Map(boardUserCloses), forced: !!input?.forced
    };
    // A new envelope can carry exactly the failed topic revision. Only an
    // actual board event may spend its one retry, never a navigation click.
    var blocked, retry = false, previousFailure = boardFailed;
    if (previousFailure) {
      if (input?.boardJson && input !== boardJsonInput) return;
      if (typeof input === "string" && previousFailure.topics.size) {
        try { input = streamInputResolve("board", hash, input); }
        catch (error) { boardApplyError("Board apply failed", "resolve", error); }
      }
      // Preparing this event can synchronously flush the layout scheduler.
      previousFailure.snapshot?.cancel();
      blocked = new Set();
      previousFailure.topics.forEach(function (record, key) {
        if (record.rev !== boardInputHash(input, key)) return;
        if (record.spent) blocked.add(key);
        else retry = true;
      });
      if (hash === previousFailure.hash && !previousFailure.topics.size) {
        if (previousFailure.spent) return;
        retry = true;
      }
      if (!retry && blocked.size && hash === previousFailure.hash &&
          Object.values(boardPending).every(function (reason) { return reason === "failed"; })) return;
    }
    var apply, failed = false, failure, phase = "prepare";
    function skipped(reason) {
      if (explicit && !options?.lifecycle) console.warn("Board apply skipped", reason);
    }
    function currentJson() {
      if (!boardJsonActive || !boardJsonInput) return;
      if (input !== boardJsonInput) skipped("coalesced");
      input = boardJsonInput;
      hash = input.rev;
      before.forced = !!input.forced;
      if (blocked) blocked.forEach(function (key) {
        if (previousFailure.topics.get(key).rev !== boardInputHash(input, key)) blocked.delete(key);
      });
    }
    function run(write) {
      if (!write) return;
      phase = "apply";
      try { return write(); }
      finally {
        try { write.dispose(); }
        catch (error) { phase = "dispose"; throw error; }
      }
    }
    function restore() {
      // A raw event can fail before its topics are known. Keep keys from
      // either prepare without parsing the input a third time.
      if (boardLatest !== before.latest && boardLatest?.html) before.canonical = boardLatest.html;
      if (boardPending !== before.pending) before.guards = boardPending;
      boardRestoreSwap(before, el, input);
    }
    function keepFailed() {
      if (before.scope !== boardOwn) return;
      try { restore(); }
      catch (error) { boardApplyError("Board apply failed", "restore", error); }
      try { boardKeepFailed(hash, input, before.canonical, previousFailure, before.guards); }
      catch (error) { boardApplyError("Board apply failed", "diagnostics", error); }
    }
    function complete() {
      if (before.scope !== boardOwn) return;
      boardFailed = null;
      if (!blocked?.size) return;
      var topics = new Map();
      blocked.forEach(function (key) {
        topics.set(key, previousFailure.topics.get(key));
        boardPending[key] = "failed";
      });
      boardFailed = { hash: hash, topics: topics, spent: true };
    }
    function recover() {
      if (failed) boardApplyError(batch ? "Dashboard region apply failed" : "Board apply failed", phase, failure);
      if (before.scope !== boardOwn) return;
      if (retry) return keepFailed();
      try {
        restore();
        currentJson();
        // Resync through the same renderer, with the normal interaction guards.
        phase = "prepare";
        if (run(prepareSwap("board", hash, input, true, forced, blocked, options?.reconcileOrder)) === true) {
          complete();
          return;
        }
        console.error("Board apply failed", "resync skipped");
      } catch (error) { boardApplyError("Board apply failed", "resync " + phase, error); }
      keepFailed();
    }
    function commit() {
      if (!failed) {
        try {
          var result = run(apply);
          if (result === true) complete();
          if (result === "generation") { skipped(result); keepFailed(); }
          if (result !== "coalesced" || !explicit) return;
        } catch (error) { failed = true; failure = error; }
      }
      recover();
    }
    try {
      if (explicit) currentJson();
      apply = prepareSwap("board", hash, input, still, forced, blocked, options?.reconcileOrder);
    } catch (error) { failed = true; failure = error; }
    if (batch) batch.push(commit);
    else commit();
  }
  function boardApplyError(prefix, phase, error) {
    // Error messages, stack headers and source URLs may contain board text.
    // Keep the exception class and source positions for bundle attribution.
    var type = "exception", positions = [];
    try {
      if (/^(?:Error|TypeError|RangeError|ReferenceError|SyntaxError|DOMException)$/.test(error?.name)) type = error.name;
      if (typeof error?.stack === "string") error.stack.split("\n", 9).forEach(function (line) {
        var location = /:(\d+:\d+)\)?$/.exec(line);
        if (location) positions.push(location[1]);
      });
    } catch (_) {}
    console.error(prefix, phase, type, positions.join(" "));
  }
  function boardRestoreSwap(before, el, input) {
    var attempted = boardSeen;
    boardRendered = before.rendered;
    boardPending = before.pending;
    boardLatest = before.latest;
    boardImmediate = before.immediate;
    Object.assign(boardOwn, before.own);
    before.closes.forEach(function (marker, key) {
      if (!boardUserCloses.has(key) && marker.scope === boardOwn) boardCloseArm(key, marker);
    });
    if (before.forced) input.forced = true;
    // A graft can stamp data-th before replacing the body. Only trust
    // unchanged live sections that agree with both sides of the attempt.
    boardSeen = Object.create(null);
    if (el.getAttribute("data-h") !== before.hash) {
      if (before.hash === null) el.removeAttribute("data-h");
      else el.setAttribute("data-h", before.hash);
    }
    function verify(n) {
      var name = topicKey(n), key = "t:" + name;
      if (name === null) return;
      var h = n.getAttribute("data-th");
      // JSON writes seen in place. Cross-check the immutable prior input
      // without walking or parsing the lazy topic map on every stream event.
      var prior = boardInputHash(boardRendered, name) || before.seen[key];
      if (h && h === prior && h === attempted[key] && h === before.seen[key]) boardSeen[key] = h;
    }
    Array.prototype.forEach.call(el.children, verify);
    window.WsCards?.docked().forEach(verify);
    var preview = window.WsOverview?.previewNode?.();
    if (preview) verify(preview);
    before.seen = boardSeen;
  }
  function boardInputHash(input, key) {
    if (!input?.topics) return;
    return input.hashes?.[key] || Object.getOwnPropertyDescriptor(input.topics, key)?.value?.getAttribute("data-th");
  }
  function boardKeepFailed(hash, input, canonical, previous, guards) {
    if (typeof input !== "string") canonical = input;
    var topics = new Map(), fresh = false;
    if (canonical?.topics) {
      var keys = new Set(Object.keys(canonical.topics).concat(Object.keys(boardRendered?.topics || {})));
      keys.forEach(function (key) {
        var old = boardInputHash(boardRendered, key) || boardSeen["t:" + key];
        var next = boardInputHash(canonical, key);
        if (old && old === next) return;
        // A deferred sibling was never attempted. Its release must remain
        // independent of the failed topic's retry budget.
        if (guards?.[key] === "edit" || guards?.[key] === "selection") {
          boardPending[key] = guards[key];
          return;
        }
        var prior = previous?.topics.get(key);
        var spent = !!prior && prior.rev === next;
        topics.set(key, { rev: next, spent: spent });
        if (!spent) fresh = true;
        boardPending[key] = "failed";
      });
    }
    // Unkeyable HTML uses the region hash. Never retain a failed DOM tree.
    var failure = boardFailed = { hash: hash, topics: topics, spent: previous?.hash === hash };
    if (topics.size ? !fresh : failure.spent) return;
    failure.snapshot = wsWritePhase(function () {
      failure.snapshot = null;
      if (boardFailed !== failure || pageHidden() || pendingRegions.has("board") ||
          boardDragHeld || deferred || !canForceResyncBoard() || boardResyncInFlight()) return;
      // Omit the resume hash to request a fresh snapshot without resetting
      // the JSON controller or treating a rendering error as a disconnect.
      try { connect(true); }
      catch (error) { boardApplyError("Board apply failed", "snapshot", error); }
    });
  }
  // --- incremental board inputs ---------------------------------------------
  // These are immutable incoming snapshots, not the live DOM. Hidden pages,
  // editing, overview and dragging may defer several events; the newest input
  // must include all earlier changes even though none has reached morphBoard.
  // Canonical nodes are parsed once, then cloned only for changed sections.
  function boardInputFull(html) {
    var nodes = Array.prototype.slice.call((typeof html === "string" ? frag(html) : html).childNodes), topics = Object.create(null), order = [], before = [], after = [], past = false;
    for (var i = 0; i < nodes.length; i++) {
      var n = nodes[i], key = topicKey(n);
      if (key === null) { (order.length ? after : before).push(n); if (order.length && n.nodeType === 1) past = true; continue; }
      if (past || !n.getAttribute("data-th") || Object.prototype.hasOwnProperty.call(topics, key)) return null;
      topics[key] = n; order.push(key);
    }
    return { topics: topics, order: order, before: before, after: after };
  }
  function boardNodes(input, live) {
    if (typeof input === "string") return Array.prototype.slice.call(frag(input).childNodes);
    function clone(n) { return n.cloneNode(true); }
    return input.before.map(clone).concat(input.order.map(function (key) {
      // A known hash reuses the live node without parsing a lazy topic; inputs
      // without hashes compare the node's own.
      var old = live && live["t:" + key], hash = input.hashes && input.hashes[key];
      if (old && hash && boardSeen["t:" + key] === hash) return old;
      var n = input.topics[key];
      return old && boardSeen["t:" + key] === topicSeen(n) ? old : clone(n);
    }), input.after.map(clone));
  }
