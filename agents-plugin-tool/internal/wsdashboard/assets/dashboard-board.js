  // --- region swap -----------------------------------------------------------
  // The mode pseudo-region's hash is unknown to the page until the first
  // event carries it; an empty hash makes the server send it once. A region
  // update held back while the tab is hidden (hiddenRegions, see connect)
  // counts as held: a reconnect meanwhile names its hash, and the update
  // still lands when the tab shows.
  var modeHash = "", hiddenRegions = {}, treeRendered = null, entryRendered = null, panelRendered = null;
  // pageHidden tells whether nobody sees the page (a hidden tab, or a frame
  // the shell hides): region updates are held (hiddenRegions) while it
  // holds, and land when it ends (showRegions).
  function pageHidden() { return docHidden() || shHidden; }
  function held(withoutBoard) {
    return q("[data-region]").filter(function (el) { return !withoutBoard || el.getAttribute("data-region") !== "board"; }).map(function (el) {
      var name = el.getAttribute("data-region"), p = hiddenRegions[name];
      return name + "." + (p ? p.hash : el.getAttribute("data-h"));
    }).concat(mode !== "index" ? ["mode." + modeHash] : []).join(",");
  }
  // The board's lazy history (wswhiteboard stream.js) fetches the complete
  // sections of the topics a "name=..." or "target=..." query names.
  // The route answers with an ETag; no-cache revalidates every request, so
  // an unchanged answer costs a 304 and never shows a stale one.
  window.wbHistoryFetch = function (query) {
    if (!rid || !window.fetch) return Promise.resolve([]);
    return fetch("/s/" + rid + "/topic?" + query, { credentials: "same-origin", cache: "no-cache" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (res) { return res && Array.isArray(res.topics) ? res.topics : []; });
  };
  // Bounded reads (stream-range.js) answer one object: a lazy gap's page
  // ("name=...&before=N|after=N&limit=K") or a panel body ("...&entry=eN").
  window.wbHistoryRange = function (query) {
    if (!rid || !window.fetch) return Promise.resolve(null);
    return fetch("/s/" + rid + "/topic?" + query, { credentials: "same-origin", cache: "no-cache" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    });
  };
  // Hydrated history kept in the top shell's memory (shellMemo), across
  // frames and their eviction: one entry per topic answer, keyed by
  // everything the answer depends on that the page can see — the session,
  // the theme and language cookies the route renders with, the board's
  // history image stamp, and the topic section's own hash (data-th), which
  // moves with any change to the topic. Bounded to 128 answers and about
  // 8 MB of HTML. Only whole-topic name= answers are stored: tail=, range
  // and entry= answers never pass through it, so none can serve a later
  // whole-topic lookup.
  function historyCookie(name) {
    var m = new RegExp("(?:^|;\\s*)" + name + "=([^;]*)").exec(doc.cookie || "");
    return m ? m[1] : "";
  }
  function historyCacheKey(name, th, stamp) {
    return [rid, historyCookie("ws_dashboard_theme"), historyCookie("ws_dashboard_lang"), stamp, th, name].join("\u0000");
  }
  window.wbHistoryCache = {
    get: function (name, th, stamp) {
      var m = rid && th ? shellMemo("ws.topic-history", 128, 4 << 20) : null;
      return m ? m.get(historyCacheKey(name, th, stamp)) : undefined;
    },
    put: function (name, th, stamp, html) {
      var m = rid && th && typeof html === "string" ? shellMemo("ws.topic-history", 128, 4 << 20) : null;
      if (m) m.set(historyCacheKey(name, th, stamp), html);
    }
  };
  // A deferred board swap lands still (no board motion), so the board never
  // moves under a just-blurred input.
  function prepareSwap(name, hash, html, still) {
    var el = region(name);
    if (!el) return;
    if (name === "tree" && typeof treeLazyDrop === "function" && treeLazyDrop(el, hash, html)) return;
    var board = name === "board";
    if (board && boardReturnTimer) still = true;
    if (el.getAttribute("data-h") === hash && !(board && (Object.keys(boardPending).length || html && html.boardJson))) { if (/^(board|tree|entries|panels)$/.test(name)) html = streamInputResolve(name, hash, html); if (/^(tree|entries|panels)$/.test(name)) keyedInputDropNodes(html); if (board) { deferred = null; boardReturnApply(); } if (name === "rail") { if (railGate) railGate.forget(); if (typeof html !== "string") railRendered = html; } if (name === "tree" && typeof html !== "string") treeRendered = html; if (name === "entries" && typeof html !== "string") entryRendered = html; if (name === "panels" && typeof html !== "string") panelRendered = html; return; }
    var boardUpdate = null, kept = null;
    var stageJank = board && typeof WsJank !== "undefined" && WsJank ? WsJank : null;
    var stages = stageJank ? Object.create(null) : null, stagePhase = null, stageTick = 0;
    function stageMark(phase) {
      var tick = stageJank.now();
      if (stagePhase) stages[stagePhase].dur += tick - stageTick;
      if (phase && !stages[phase]) stages[phase] = { start: tick, dur: 0 };
      stagePhase = phase;
      stageTick = tick;
    }
    try {
    if (board && window.WsCards && window.WsCards.dragging && window.WsCards.dragging()) { boardDragHeld = { hash: hash, html: html }; return; }
    if (board && typeof boardJsonPrepare === "function" && html && html.boardJson) {
      var jsonApply = boardJsonPrepare(hash, html, still);
      if (jsonApply) { if (!jsonApply.dispose) jsonApply.dispose = function () {}; return jsonApply; }
    }
    // A rail render from before the layout change this page saw applied
    // would undo it on screen until the next one: it is dropped, and the
    // render after the change follows.
    if (name === "rail" && WsRail && WsRail.staleRail(html, railMinGen)) return;
    // A rail swap waits from a press on a grip or bar until it ends, while
    // a row's rename is open, and while a layout change posts (railGate),
    // and lands when that ends (railRelease).
    if (name === "rail" && railGate && railGate.offer({ hash: hash, html: html })) return;
    if (name === "head") {
      if (labelEditing()) { headHeld = { hash: hash, html: html }; return; }
      headHeld = null;
    }
    if (board) {
      // Mixed fallback is still inside the keyed transaction. Only an
      // independent legacy apply needs a new outer viewport capture.
      var shared = typeof boardJsonLegacyApply !== "undefined" && boardJsonLegacyApply && boardJsonLegacyApply.token;
      if (!shared && typeof BoardScroll !== "undefined") boardUpdate = BoardScroll.beginUpdate("board");
      deferred = null;
      html = streamInputResolve(name, hash, html);
      var canonical = typeof html === "string" ? null : html;
      var change = shared && boardJsonLegacyApply.change;
      if (boardUpdate && canonical && boardLatest && boardLatest.hash !== hash && boardLatest.html) {
        if (canonical.boardJson) change = boardJsonUpdate(hash, canonical);
        else {
          change = { arrivals: 0 };
          var livePatch = typeof boardMotionLive !== "undefined" && boardMotionLive?.deref() === canonical;
          change.arrivals = boardLegacyArrivals(boardLatest.html, canonical, livePatch ? change : null);
        }
      }
      boardOffered = !boardLatest || boardLatest.hash !== hash ? { hash: hash, previous: boardLatest ? boardLatest.html : boardRendered, input: canonical } : null;
      boardLatest = { hash: hash, html: canonical };
      var boardPrev = boardRendered;
      var staged = boardStageInput(boardLatest.html || html);
      if (staged === null && typeof html === "string") {
        // The next release retries only this unkeyable snapshot.
        boardLatest.raw = html;
        boardRecordPending(); boardPendingBadge();
        finish();
        return;
      }
      html = staged;
    }
    var pin = (name === "entries" || name === "convlive") && pinned();
    // #rlist owns rail scrolling. Other panes' contents do not move during
    // a rail swap; only the standalone page's sticky rail can move the
    // document offset, which still needs preserving.
    var pageScroller = name === "rail" && doc.scrollingElement;
    var scroll = name === "rail" ? (pageScroller && !pageScroller.wbScrollOwner ? [[pageScroller, pageScroller.scrollTop]] : []) : scrollState();
    var ctok = name === "entries" || name === "convlive" ? ConvoScroll.captureAnchor() : null;
    var treeFocus = name === "tree" ? doc.activeElement : null;
    var panelReader = name === "panels" ? panelReaderState(el) : null;
    if (stageJank) stageMark("capture");
    var answers = board ? boardRead(readAnswers) : null;
    if (name === "rail") wsAdmissionCapture();
    var railTop = name === "rail" ? railScrollTop() : null, railFoc = name === "rail" ? railFocus() : null;
    var frameH = board ? boardRead(frameHeights) : null;
    var history = board ? captureBoardHistory() : null;
    // The board keeps no outer pixel state: the current card's key is it. Only
    // the current card's inner scroller (and the docked panes) is captured.
    var anchored = board ? anchorCards() : null;
    kept = board ? boardKeep() : null;
    if (stageJank) stageMark(null);
    var ended = false;
    function finish() {
      if (ended) return;
      ended = true;
      if (kept && kept.h.end) kept.h.end();
      if (boardUpdate) BoardScroll.commitUpdate(boardUpdate);
    }
    var apply = function () {
      var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("board", { op: "swap", region: name }) : null;
      try {
        if (boardUpdate && boardUpdate.gen !== BoardScroll.generation()) return;
        if (name === "tree" || name === "rail" || board) {
          if (window.WsOverview && window.WsOverview.notifyAgentsChanged) window.WsOverview.notifyAgentsChanged();
        }
        if (name === "rail" && WsRail && typeof html !== "string") {
          var railMerged = WsRail.mergeRows(el, railRendered, html);
          railRendered = html;
          if (railMerged !== null) {
            railHoverUpdates = null;
            el.setAttribute("data-h", hash);
            if (railMerged) { syncSpinnerPhases(el); fmtTimes(el); railMarks(); railScrollTo(railTop); railRefocus(railFoc); apScan(el, "rail"); window.WsCompanion?.railRowsChanged?.(); }
            return;
          }
          var railInput = html;
          html = railInput.parsed || WsRail.rowInputHTML(railInput);
          // Installation consumes all scratch DOM; canonical strings survive.
          railInput.parsed = null;
          Object.keys(railInput.rows).forEach(function (id) { railInput.rows[id].node = null; });
          railHoverUpdates = null;
        }
        if (name === "rail" && railHoverUpdates && railHoverUpdates(html)) {
          el.setAttribute("data-h", hash);
          return;
        }
        // The entries merge and the board morph prepare only the nodes they
        // insert; tree and panel row merges prepare only changed units too.
        // A finished reply's mermaid
        // fences draw once merged; the streaming reply (convlive) keeps them
        // code blocks.
        var ins = null, convoRegion = name === "entries" || name === "convlive";
        var wbBatch = (board || name === "convlive") && typeof wbUpdateBeginBatch === "function";
        if (wbBatch) wbUpdateBeginBatch();
        try {
          if (convoRegion) convoSwapping++;
          try {
            if (/^(tree|entries|panels)$/.test(name)) html = streamInputResolve(name, hash, html);
            if (name === "entries") {
              var entryNext = typeof html === "string" ? null : html;
              mergeEntriesRegion(el, entryNext || html, pin, entryRendered);
              entryRendered = entryNext;
            }
            else if (name === "tree") {
              var treeNext = typeof html === "string" ? null : html;
              ins = treeNext && mergeTreeRows(el, treeRendered, treeNext);
              treeRendered = treeNext;
              if (!ins) {
                if (treeNext) el.replaceChildren.apply(el, Array.from(keyedInputNodes(treeNext, "ws-tree-row-", treeRowNode).childNodes));
                else el.innerHTML = html;
                restoreOpen(el); fmtTimes(el); sweepOutImgs(el);
              } else ins.forEach(function (n) { restoreOpen(n); fmtTimes(n); sweepOutImgs(n); });
            }
            else if (name === "panels") {
              var panelNext = typeof html === "string" ? null : html;
              ins = panelNext && mergePanelRows(el, panelRendered, panelNext);
              panelRendered = panelNext;
              if (!ins) {
                if (panelNext) el.replaceChildren.apply(el, Array.from(keyedInputNodes(panelNext, "ws-panel-row-", panelRowNode).childNodes));
                else el.innerHTML = html;
                restoreOpen(el); fmtTimes(el); sweepOutImgs(el);
              } else ins.forEach(function (n) { restoreOpen(n); fmtTimes(n); sweepOutImgs(n); });
            }
            else if (board) {
              if (stageJank) stageMark("morph");
              var ovLive = window.WsOverview && window.WsOverview.previewNode ? window.WsOverview.previewNode() : null;
              ins = morphBoard(el, html, boardPrev);
              var incarnation = el.querySelector('template[data-history-images][data-board-incarnation]');
              if (incarnation) root.setAttribute("data-board-incarnation", incarnation.getAttribute("data-board-incarnation"));
              if (ovLive && ovLive.isConnected) {
                patchOverviewPreview(html, boardPrev);
                var preview = window.WsOverview.previewNode();
                if (preview && preview.isConnected && topicKey(preview) !== null) virtualDescribeNode(preview);
              }
              if (window.wbHistory && window.wbHistory.sweep) window.wbHistory.sweep();
              ins.forEach(bandBoard);
              if (stageJank) stageMark(null);
              ins.forEach(function (n) {
                if (stageJank) stageMark("history");
                if (n.tagName === "TEMPLATE") {
                  if (n.hasAttribute("data-history-topic") && n.hasAttribute("data-lazy") && window.wbHistory) window.wbHistory.init(n);
                  if (stageJank) stageMark(null);
                  return;
                }
                var taken = n && n.__wbVirtualTaken || null;
                if (taken) delete n.__wbVirtualTaken;
                // Match the actual installed section, including a retained
                // frame graft. Staged, virtual and restored bodies stay still.
                var target = change && change.motion;
                if (!taken && target && !boardPending[target.topic] && topicKey(n) === target.topic &&
                    !n.hasAttribute("data-wb-virtual")) target.section = n;
                // Materialize the reader's older pages before restoring disclosures
                // and frame heights, including immutable panel versions off the tail.
                if (window.wbHistory) {
                  window.wbHistory.init(n);
                  window.wbHistory.restore(n, history);
                  if (taken && taken.history) window.wbHistory.restore(n, taken.history);
                }
                if (stageJank) stageMark("disclosure");
                watchBoard(n);
                if (taken && taken.openDetails && typeof virtualRestoreOpen === "function") virtualRestoreOpen(n, taken.openDetails, { stashed: true });
                restoreOpen(n);
                fmtTimes(n);
                sweepOutImgs(n);
                if (stageJank) stageMark("frames");
                if (taken && taken.frameH) setFrameHeights(n, taken.frameH);
                setFrameHeights(n, frameH);
                mountFrames(n);
                if (stageJank) stageMark("answers");
                if (taken && taken.answers) writeAnswers(n, taken.answers);
                writeAnswers(n, answers);
                if (taken && taken.scrollTop) n.scrollTop = taken.scrollTop;
                if (stageJank) stageMark("decoration");
                if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(n);
                // A placeholder a swap brought (the viewport bands mount it later)
                // takes the mark too, and its frame takes it once mounted.
                if (stageJank) stageMark("frames");
                q(".doc-frame", n).forEach(function (f) { f.wbKeep = true; });
                if (stageJank) stageMark(null);
              });
              if (stageJank) stageMark("post");
              // The morph retains unchanged topic nodes, including hydrated closed
              // pages. Their image frames still follow the board's external-file stamp.
              if (window.wbHistory && window.wbHistory.refreshImages) window.wbHistory.refreshImages(doc);
            } else if (name === "convlive") {
              swapConvLive(el, html);
              if (typeof wbSyncFromServer === "function") wbSyncFromServer();
            } else {
              if (name === "rail" && typeof html !== "string") el.replaceChildren.apply(el, Array.from(html.childNodes));
              else el.innerHTML = html;
              if (name === "rail" && WsRail) railHoverUpdates = WsRail.hoverUpdates(el);
              restoreOpen(el);
              fmtTimes(el);
              sweepOutImgs(el);
            }
          } finally {
            if (convoRegion) convoSwapping--;
          }
          if (/^(tree|entries|panels)$/.test(name)) keyedInputDropNodes(html);
          syncSpinnerPhases(el);
          el.setAttribute("data-h", hash);
          if (board) {
            indexFrames();
            if (window.WsPanelCard && window.WsPanelCard.sync) window.WsPanelCard.sync();
            if (window.wbForm) window.wbForm();
            bindCapsuleNotes();
            if (window.WsBoardNotes) window.WsBoardNotes.syncPills(el);
            if (window.BoardPopupComposer) window.BoardPopupComposer.shared().reanchor(el);
            mermaid(ins);
            math(ins);
            syncChips();
            // Keyed note markers retain their image homes in the shared popup
            // or composer row; reconcile attachments after restoring the store.
            if (ctext) { syncMarkers(); renderImgs(); }
            // An input-held selection is already a value snapshot, even when its
            // source frame leaves the board during an update.
            if (mpend && !mpend.locked && mpend.frame && !doc.contains(mpend.frame)) hideMention();
          }
          if (board || name === "convlive") {
            applySent(board);
            if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
          }
        } finally {
          if (wbBatch && typeof wbUpdateEndBatch === "function") wbUpdateEndBatch();
        }
        if (name === "convlive" || name === "entries") outboxSync();
        if (name === "panels") { wpSync(); restorePanelReader(el, panelReader); }
        if (name === "git") gpSwapped();
        if (treeFocus && treeFocus.isConnected && doc.activeElement !== treeFocus) treeFocus.focus({ preventScroll: true });
        if (stageJank) stageMark("settle");
        restoreScroll(scroll);
        if (board) {
          anchorSettle(anchored);
          boardRecordPending(); boardPendingBadge(); boardHoldIndicators();
          if (window.WsCards && window.WsCards.syncUnheldAsks) window.WsCards.syncUnheldAsks();
          if (typeof boardDialSync === "function") boardDialSync();
          if (window.WsOverview && window.WsOverview.refresh) window.WsOverview.refresh();
          if (!boardRelease) boardReturnApply();
          if (typeof boardJsonApplied === "function") boardJsonApplied(boardLatest && boardLatest.html, boardPrev);
          if (boardUpdate) {
            boardUpdate.arrivals = change ? change.arrivals : 0;
            if (still) boardUpdate.follow = false;
          }
          boardApplied();
          if (!shared && !still && change && typeof boardMotionPlay === "function" &&
              (canonical.boardJson ? !canonical.snapshot : livePatch)) boardMotionPlay(change, canonical);
        }
        if (kept) kept.h.apply();
        if (stageJank) stageMark(null);
        if (ctok) ConvoScroll.restoreAnchor(ctok); // FOLLOW re-pins; READING keeps its anchor still
        if (live && TAB[name]) queueSwapDot(TAB[name]);
        if (name === "tree" || name === "convlive") drawerWait();
        if (name === "tree") agSwapped();
        if (TL_REGIONS[name]) { delete tlHeld[name]; tlCount(); }
        if (name === "convlive") {
          syncBadge();
        }
        if ((name === "convlive" || name === "entries" || name === "tree") && typeof convMotionSync === "function") convMotionSync(name);
        // A list that arrives while a / waits in the box opens the picker.
        if (name === "cmds" && slash) slash.sync();
        if (name === "head" && !sseOn) connected(false);
        if (name === "head") labelSwapped();
        if (name === "rail") {
          window.WsCompanion?.railSwapped?.();
          railMarks(); railScrollTo(railTop); railRefocus(railFoc);
        }
        if (name === "head" || name === "convlive") leadSwapped(name);
        if ((name === "convlive" || name === "entries" || name === "ctx" || name === "head") && typeof miniFrameNotifyRegion === "function") miniFrameNotifyRegion(name);
        if (name === "rail" || name === "sessions") apScan(el, name);
        } finally {
          finish();
          if (stageJank) {
            stageMark(null);
            Object.keys(stages).forEach(function (phase) {
              var meta = { op: "apply", region: "board", phase: phase };
              if (/^(history|disclosure|frames|answers|decoration)$/.test(phase)) meta.count = ins ? ins.length : 0;
              stageJank.stage("board", meta, stages[phase].start, stages[phase].dur);
            });
          }
          if (jTok) WsJank.end(jTok);
          }
    };
    apply.dispose = finish;
    return apply;
    } catch (e) {
      if (kept && kept.h.end) kept.h.end();
      if (boardUpdate) BoardScroll.commitUpdate(boardUpdate);
      throw e;
    }
  }
  function swap(name, hash, html, still) {
    var apply = prepareSwap(name, hash, html, still);
    if (apply) apply();
  }
  function applyRegions(updates) {
    var applies = [];
    function report(error) {
      if (typeof console !== "undefined" && console.error) console.error("Dashboard region apply failed", error);
    }
    updates.forEach(function (ev) {
      try {
        var apply = prepareSwap(ev.name, ev.hash, ev.html);
        if (apply) applies.push(apply);
      } catch (error) { report(error); }
    });
    // Keep the isolation that separate stream messages had: a broken region
    // cannot discard its neighbors or the event that forced this flush.
    applies.forEach(function (apply) {
      try { apply(); } catch (error) { report(error); }
      finally { try { apply.dispose(); } catch (error) { report(error); } }
    });
    // Equal hashes, lazy trees and JSON boards can skip the normal swap's
    // title update. Release only their previews, keeping counts for regions
    // that are still waiting for a later frame.
    var recount = false;
    updates.forEach(function (ev) {
      if (TL_REGIONS[ev.name] && tlHeld[ev.name]) { delete tlHeld[ev.name]; recount = true; }
    });
    if (recount) {
      try { tlCount(); } catch (error) { report(error); }
    }
  }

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
  var boardSeen = {}, boardRendered = null, boardLatest = null, boardPending = Object.create(null), boardRelease = false;
  var boardOwn = Object.create(null), boardImmediate = Object.create(null), boardSnap = null, boardAfterApply = [];
  var boardChanges = [], boardOffered = null, boardReleaseFrame = 0, boardReleaseTimer = 0;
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
      if (ovTopic !== null && k === ovTopic) {
        ovSeen = true;
        seen[key] = boardSeen[key];
        // Claim and order using the live identity and timestamp, then substitute
        // the inert placeholder in the resolved plan below.
        want.push(ovLive);
        return;
      }
      seen[key] = h;
      // A topic that closes while the page shows it folds once: the
      // server folds a closed topic's body and settled rows under the same
      // keys an open topic uses, so the user's earlier choices for them are
      // forgotten here, and later toggles are kept again.
      var newlyClosed = !!(live[key] && n.classList.contains("closed") && !live[key].classList.contains("closed"));
      if (newlyClosed) { forgetOpen(live[key]); forgetOpen(n); }
      if (live[key] && (boardSeen[key] === h || holdEcho(live[key], prevTopics && prevTopics[k], n))) { want.push(live[key]); delete live[key]; }
      else if (live[key] && live[key].hasAttribute("data-wb-virtual") && !window.WsCards.isDocked(live[key]) && typeof virtualStashUpdate === "function" && virtualStashUpdate(live[key], n)) {
        want.push(live[key]); delete live[key];
      } else {
        if (live[key] && live[key].hasAttribute("data-wb-virtual")) {
          var taken = typeof virtualTakeCollapsed === "function" ? virtualTakeCollapsed(k) : null;
          if (!taken && typeof virtualDropCollapsed === "function") virtualDropCollapsed(k);
          if (taken) {
            if (newlyClosed) {
              taken.openDetails = null;
              if (taken.stashed) forgetOpen(taken.stashed);
              if (taken.children) taken.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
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
    // Closed topics fetched past the cap (closed pages, each nested in the
    // one before it) stay across swaps in the new control's place, since the
    // board renders only its capped section again. Closed-topic indices
    // follow close order, so a topic that newly closes pushes the oldest
    // capped one past the cap: that one moves to the head of the pages, a
    // fetched topic the new board shows itself leaves them, and the pages'
    // own control counts on from what is shown. No topic shows twice, and
    // none drops out between the capped section and the pages. A board with
    // no control holds every closed topic, and the pages go. A docked topic
    // (cards.js) stays in the gallery: in the pages a slot (closed-slot)
    // stands in its place and counts as it would.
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
        if (own && count && window.wsT) tail.textContent = window.wsT("wb.closed.showmore", left);
      }
      want.splice.apply(want, [want.indexOf(more), own ? 0 : 1].concat(pages));
      if (!own) ins.splice(ins.indexOf(more), 1);
    }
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
    changed.forEach(function (c) { if (ins.indexOf(c.n) >= 0) keepTopicHead(c.old, c.n); });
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
  // --- incremental board inputs ---------------------------------------------
  // These are immutable incoming snapshots, not the live DOM. Hidden pages,
  // editing, overview and dragging may defer several events; the newest input
  // must include all earlier changes even though none has reached morphBoard.
  // Canonical nodes are parsed once, then cloned only for changed sections.
  // Classic delivery has no projections. Only inspect changed canonical
  // sections, never hydrated history, placeholders or formatted live DOM.
  function boardLegacyArrivals(previous, next, change) {
    var count = 0, latest = null, card = null, cards = 0;
    var selector = ".wb-entry[data-entry]";
    if (change) selector += ", .card.policy[id], .arow[id], .ckrow[id]";
    function entries(section, visit) {
      if (!section) return;
      q(selector, section).forEach(function (row) {
        if (row.getAttribute("data-kind") === "system" || row.classList.contains("historical")) return;
        var id = row.getAttribute("data-entry");
        if (id === null) { visit(row.id, row, true); return; }
        visit(id, row);
        var reply = row.getAttribute("data-reply-entry");
        if (reply) visit(reply, row);
      });
    }
    next.order.forEach(function (name) {
      var before = previous.topics[name], after = next.topics[name];
      if (before === after || (before && topicSeen(before) === topicSeen(after))) return;
      var known = new Map();
      entries(before, function (id, row) { known.set(id, row); });
      entries(after, function (id, row, item) {
        var prior = known.get(id);
        if (!item && !prior) {
          known.set(id, row);
          if (++count === 1 && change) boardMotionOffer(change, name, id, id, "entry");
        } else if (change && !count && prior && prior.id === row.id && id === row.id) {
          if (item) {
            cards++;
            if (cards === 1) card = { name: name, before: prior, after: row };
          } else if (row.classList.contains("current") && prior.classList.contains("current")) {
            latest = { name: name, before: prior, after: row };
          }
        }
      });
    });
    // Classic HTML has no per-leaf refs. At most compare the current log
    // and a single unambiguous item, never deep-compare every history row.
    function edit(pair) {
      if (pair && !pair.before.isEqualNode(pair.after)) {
        boardMotionOffer(change, pair.name, pair.after.id, pair.after.id, "modified");
      }
    }
    if (!count && change) {
      edit(latest);
      if (cards === 1) edit(card);
    }
    return count;
  }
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
  function boardInputPatch(prev, ev) {
    if (!prev || !ev || typeof ev.hash !== "string" || !Array.isArray(ev.order) || !Array.isArray(ev.topics)) return null;
    var topics = Object.create(null), changes = Object.create(null);
    for (var i = 0; i < ev.topics.length; i++) {
      var t = ev.topics[i];
      if (!t || typeof t.key !== "string" || typeof t.hash !== "string" || typeof t.html !== "string" || Object.prototype.hasOwnProperty.call(changes, t.key)) return null;
      var parsed = frag(t.html), n = parsed.firstElementChild;
      if (!n || parsed.childNodes.length !== 1 || topicKey(n) !== t.key || n.getAttribute("data-th") !== t.hash) return null;
      changes[t.key] = n;
    }
    for (var j = 0; j < ev.order.length; j++) {
      var key = ev.order[j];
      if (typeof key !== "string" || Object.prototype.hasOwnProperty.call(topics, key)) return null;
      var node = changes[key] || prev.topics[key];
      if (!node) return null;
      topics[key] = node;
    }
    if (Object.keys(changes).some(function (key) { return !Object.prototype.hasOwnProperty.call(topics, key); })) return null;
    return { topics: topics, order: ev.order.slice(), before: prev.before, after: prev.after };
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
  function boardInputFragment(input) {
    var f = doc.createDocumentFragment();
    boardNodes(input).forEach(function (n) { f.appendChild(n); });
    return f;
  }
