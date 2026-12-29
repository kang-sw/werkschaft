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
  function prepareSwap(name, hash, html, still, forced, replay) {
    var el = region(name);
    if (!el) return;
    if (name === "tree" && typeof treeLazyDrop === "function" && treeLazyDrop(el, hash, html)) return;
    var board = name === "board";
    var forceBoard = board && !!(forced || html?.forced);
    if (board && (boardReturnTimer || forceBoard)) still = true;
    if (el.getAttribute("data-h") === hash && !(board && (forceBoard || Object.keys(boardPending).length || html && html.boardJson))) { if (/^(board|tree|entries|panels)$/.test(name)) html = streamInputResolve(name, hash, html); if (/^(tree|entries|panels)$/.test(name)) keyedInputDropNodes(html); if (board) { deferred = null; boardReturnApply(); } if (name === "rail") { if (railGate) railGate.forget(); if (typeof html !== "string") railRendered = html; } if (name === "tree" && typeof html !== "string") treeRendered = html; if (name === "entries" && typeof html !== "string") entryRendered = html; if (name === "panels" && typeof html !== "string") panelRendered = html; return; }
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
    var ended = false;
    function finish() {
      if (ended) return;
      ended = true;
      try { if (kept && kept.h.end) kept.h.end(); }
      finally { if (boardUpdate) BoardScroll.commitUpdate(boardUpdate); }
    }
    try {
    if (board && window.WsCards && window.WsCards.dragging && window.WsCards.dragging()) { boardDragHeld = { hash: hash, html: html }; return; }
    if (board && !replay && typeof boardJsonPrepare === "function" && html && html.boardJson) {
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
      var staged = boardStageInput(boardLatest.html || html, forceBoard);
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
    var apply = function () {
      var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("board", { op: "swap", region: name }) : null;
      try {
        if (boardUpdate && boardUpdate.gen !== BoardScroll.generation()) return "generation";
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
                var sectionKey = topicKey(n), previousTopic = sectionKey !== null && boardPrev && boardPrev.topics ? boardPrev.topics[sectionKey] : null;
                var nextTopic = sectionKey !== null && html && html.topics ? html.topics[sectionKey] : null;
                var answerChoiceResets = sectionKey === null ? Object.create(null) : boardChoiceResets(previousTopic, nextTopic, answers);
                if (taken && taken.answers) {
                  var takenChoiceResets = boardChoiceResets(previousTopic, nextTopic, taken.answers);
                  Object.keys(takenChoiceResets).forEach(function (id) { answerChoiceResets[id] = true; });
                }
                if (taken && taken.answers) writeAnswers(n, taken.answers, answerChoiceResets);
                writeAnswers(n, answers, answerChoiceResets);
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
        if (board) return true;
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
      finish();
      throw e;
    }
  }
  function swap(name, hash, html, still) {
    var apply = prepareSwap(name, hash, html, still);
    if (apply) return apply();
  }
  function applyRegions(updates) {
    var applies = [];
    function report(error) {
      if (typeof console !== "undefined" && console.error) console.error("Dashboard region apply failed", error);
    }
    updates.forEach(function (ev) {
      try {
        if (ev.name === "board") {
          boardSwapIsolated(ev.hash, ev.html, undefined, false, { batch: applies, forced: ev.forced });
          return;
        }
        var apply = prepareSwap(ev.name, ev.hash, ev.html, undefined, ev.forced);
        if (apply) applies.push(function () {
          try { apply(); } catch (error) { report(error); }
          finally { try { apply.dispose(); } catch (error) { report(error); } }
        });
      } catch (error) { report(error); }
    });
    // Keep the isolation that separate stream messages had: a broken region
    // cannot discard its neighbors or the event that forced this flush.
    applies.forEach(function (apply) {
      try { apply(); } catch (error) { report(error); }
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

