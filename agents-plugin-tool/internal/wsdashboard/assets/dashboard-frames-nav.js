  // docFrame resolves through frameWins (contentWindow -> board frame),
  // indexed again by every board swap and on any miss: a frame that moved
  // without Element.moveBefore (a pin, a reorder) took a new window, and a
  // message from a window that is no board frame finds none either way.
  var frameWins = new WeakMap();
  function indexFrames(scope) {
    if (!scope || scope.nodeType !== 1) { frameWins = new WeakMap(); scope = doc; }
    q("iframe.doc-frame", scope).forEach(function (f) {
      if (typeof virtualStats !== "undefined") virtualStats.frameIndexes++;
      if (f.contentWindow) frameWins.set(f.contentWindow, f);
    });
  }
  function docFrame(win) {
    if (!win || typeof win !== "object") return undefined;
    var f = frameWins.get(win);
    if (f && f.contentWindow === win && (inBoard(f) || convoFrame(f) || routerFrame(f))) return f;
    indexFrames();
    f = frameWins.get(win);
    return f && (inBoard(f) || convoFrame(f) || routerFrame(f)) ? f : undefined;
  }
  // Only existing board items, stream entries, stable panels and topic anchors
  // may be navigated. Topic chips never materialize unloaded closed topics.
  function boardJump(id, opts, attempt) {
    if (!attempt) {
      cancelBoardJump();
      if (typeof paletteCancel === "function") paletteCancel();
      attempt = { pages: 0, cancelled: false, controller: typeof AbortController === "function" ? new AbortController() : null };
      boardJump.attempt = attempt;
    }
    var onMiss = opts && typeof opts.onMiss === "function" && opts.onMiss;
    function active() { return !attempt.cancelled && !attempt.finished && boardJump.attempt === attempt; }
    function miss() {
      if (!onMiss || !active()) return;
      attempt.finished = true;
      try { Promise.resolve(onMiss()).catch(function () {}); } catch (_) {}
    }
    function resume(ok) {
      if (ok) boardJump(id, opts, attempt);
      else miss();
    }
    if (!active()) return;
    if (typeof id !== "string" || !/^(?:(?:item|check)-[0-9]+|[pe][1-9][0-9]*|topic-(?:[0-9a-f]{2})+)$/.test(id)) return miss();
    var isTopic = id.indexOf("topic-") === 0;
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    var jumpBatch = gate && isTopic && !attempt.gated && boardOrderBatch();
    try {
      if (gate) {
        if (!gate(function () { boardJump(id, opts, attempt); }, { keep: attempt.gated, reconcileOrder: isTopic, cancel: function () { attempt.cancelled = true; } })) return true;
        attempt.gated = true;
      }
      // Resolve a latest-entry destination only after admission applied pending
      // bytes. Freeze even a fallback through every async/gate continuation.
      if (!attempt.entryResolved) {
        attempt.entryResolved = true;
        var resolved = opts && typeof opts.resolveEntry === "function" && /^e[1-9][0-9]*$/.test(id) && opts.resolveEntry();
        attempt.entry = typeof resolved === "string" && /^e[1-9][0-9]*$/.test(resolved) ? resolved : id;
      }
      id = attempt.entry;
      if (!active()) return;
      if (doc.body.classList.contains("tk-paged") && tkApi) tkApi.leavePage();
      // A target in the conversation gallery shows there (WsCards.activate), not on the board side.
      var cvc = window.WsCards && window.WsCards.convo, held = function (n) { return !!(cvc && cvc.holds(n)); };
      if (grid && !tabShown("board") && !held($(id))) setTab("board");
      // Keep the destination mounted through hydration and history selection.
      if (!jumpBatch) jumpBatch = BoardViewport.beginUpdate("board-jump");
      var quiet = !!(opts && opts.quiet), lopts = quiet ? { quiet: true } : undefined;
      if (attempt.gated) lopts = { quiet: quiet, keep: true };
      var alternate = id.replace(/^(item|check)-/, function (s) { return s === "item-" ? "check-" : "item-"; });
      if (typeof virtualHydrateForTarget === "function") {
        virtualHydrateForTarget(id);
        if (alternate !== id) virtualHydrateForTarget(alternate);
      }
      var target = null, unfoldTopic = window.WsCards && window.WsCards.unfoldTopic;
      var fetched = !!attempt.historyLoaded;
      function lookup(b) {
        target = window.wbHistory.loadTarget(b, id, unfoldTopic, fetched, lopts) ||
          (alternate !== id && window.wbHistory.loadTarget(b, alternate, unfoldTopic, fetched, lopts));
        return !!target;
      }
      if (!isTopic && window.wbHistory) {
        boardBoxes().some(lookup);
        if (!target && !fetched && typeof virtualHydrateLazyTopics === "function" && virtualHydrateLazyTopics()) boardBoxes().some(lookup);
      }
      var loaded = !!target;
      // loading() claims the landing. For a caller awaiting a definitive
      // result, perform one post-load lookup without starting another fetch.
      var waiting = !target && !fetched && !isTopic && window.wbHistory && window.wbHistory.loading &&
        [window.wbHistory.loading(id), alternate !== id && window.wbHistory.loading(alternate)].filter(Boolean);
      if (waiting && waiting.length) {
        // One failed item alias cannot rule out the other pending alias.
        if (onMiss && waiting.length > 1) waiting = waiting.map(function (p) {
          return Promise.resolve(p).catch(function () { return false; });
        });
        Promise.all(waiting).then(function (results) {
          if (!results.some(Boolean)) return miss();
          if (onMiss) attempt.historyLoaded = true;
          boardJump(id, opts, attempt);
        }).catch(miss);
        return true;
      }
      if (!target) target = $(id) || (alternate !== id && $(alternate));
      if (!target && fetched) return miss();
      // A target in a stub's body jumps once the stubs fill.
      var stubs = !target && typeof boardStubWait === "function" && boardStubWait(attempt);
      if (stubs) {
        var finishStubs = function (n) {
          try { resume(n); }
          finally { if (attempt.stubPending) attempt.stubPending--; if (typeof virtualReclaim === "function") virtualReclaim(); }
        };
        stubs.then(finishStubs, function () { finishStubs(false); }).catch(miss);
        return true;
      }
      if (!target && !isTopic) {
        var more = boardQ("button.closed-more[data-closed-next]")[0];
        // A cancelled loader still owns its disabled cursor until fetch/batch
        // cleanup finishes. Wait for that owner before retrying the latest jump.
        if (more && more.disabled && more.wbClosedLoad) {
          if (onMiss && attempt.closedWait === more.wbClosedLoad) return miss();
          if (onMiss) attempt.closedWait = more.wbClosedLoad;
          more.wbClosedLoad.then(function () { boardJump(id, opts, attempt); }).catch(miss);
          return true;
        }
        // Ten pages bound both network work and retained archive DOM per jump.
        var pending = more && !more.disabled && attempt.pages < 10 && (++attempt.pages, loadClosed(more, attempt));
        if (pending && pending.then) {
          pending.then(resume).catch(miss);
          return true;
        }
      }
      if (!target || (target.id !== id && target.id !== alternate) || !inBoard(target)) return miss();
      if (isTopic && (target.tagName !== "SECTION" || !target.hasAttribute("data-topic"))) return miss();
      function reveal() {
        if (!active()) return;
        if (onMiss) attempt.finished = true;
        if (unfoldTopic) unfoldTopic(target);
        // A panel opens like a <details>, except for a paired card's reply band
        // (#eR): reaching the answer does not unfold the card it answers.
        for (var p = target; p && inBoard(p); p = p.parentNode) {
          if (p.tagName === "DETAILS") p.open = true;
          else if (p.tagName === "DIV" && !quiet && p.classList.contains("entry-panel") && !target.closest(".wb-pair-reply")) wbPanelApi().setOpen(p, true);
        }
        if (isTopic && window.wbHistory && window.wbHistory.navigate) {
          window.wbHistory.navigate(target, { alignBottom: true, behavior: "instant", keep: attempt.gated });
          return;
        }
        var phased = typeof wsReadPhase === "function" && typeof wsWritePhase === "function";
        function revealActive() { return !attempt.cancelled && boardJump.attempt === attempt; }
        if (held(target)) {
          window.WsCards.activate(target);
          if (phased) {
            wsWritePhase(function () {
              if (!revealActive() || target.isConnected === false) return;
              target.scrollIntoView({ block: "nearest", behavior: "instant" });
            }, { owner: attempt, key: "board-jump-reveal" });
          } else target.scrollIntoView({ block: "nearest", behavior: "instant" });
          return;
        }
        var w = window.wbHistory, anchor = window.WsBoardAnchor, card = anchor && anchor.owner(target);
        // loadTarget has already navigated to an exact history target.
        if (!loaded && card === target) { anchor.select(card, { smooth: false, keep: attempt.gated, alignBottom: isTopic }); return; }
        if (!loaded && w && w.navigate) w.navigate(target, { behavior: "instant", keep: attempt.gated });
        else if (!loaded && window.WsCards && window.WsCards.activate) window.WsCards.activate(target);
        // History targets were anchored by the loader; never scroll their clip.
        if (!target.closest(".wb-history")) {
          if (!loaded && (!w || !w.navigate)) {
            if (card) anchor.select(card, { smooth: false, keep: attempt.gated });
            if (phased) {
              var job = { owner: attempt, key: "board-jump-reveal" };
              wsReadPhase(function () {
                if (!revealActive() || target.isConnected === false) return;
                var navCol = $("bcol"), bs = window.WsBoardScroll;
                var ownsCol = !!(bs && bs.owns(navCol));
                var jumpPos = null, knownTop = 0;
                if (ownsCol && navCol && navCol.isConnected !== false) {
                  knownTop = navCol.scrollTop;
                  jumpPos = knownTop + target.getBoundingClientRect().top - navCol.getBoundingClientRect().top;
                }
                wsWritePhase(function () {
                  if (!revealActive() || target.isConnected === false) return;
                  var curBs = window.WsBoardScroll;
                  if (ownsCol && jumpPos !== null && curBs && curBs.owns(navCol)) {
                    curBs.jump(jumpPos, { behavior: "instant", knownTop: knownTop });
                  } else target.scrollIntoView({ block: "start", behavior: "instant" });
                  if (card && anchor && anchor.land) anchor.land(target);
                }, job);
              }, job);
            } else {
              if (window.WsBoardScroll && window.WsBoardScroll.owns($("bcol"))) {
                var navCol = $("bcol");
                window.WsBoardScroll.jump(navCol.scrollTop + target.getBoundingClientRect().top - navCol.getBoundingClientRect().top, { behavior: "instant", knownTop: navCol.scrollTop });
              } else target.scrollIntoView({ block: "start", behavior: "instant" });
              if (card && anchor.land) anchor.land(target);
            }
          }
        }
      }
      var targetTopic = !isTopic && target.closest && target.closest("section.topic[data-topic]");
      if ((isTopic || (targetTopic && targetTopic.hasAttribute && targetTopic.hasAttribute("data-state-filtered"))) && window.WsCards && window.WsCards.revealTopic) {
        if (!isTopic) loaded = false;
        // The reveal may re-filter and reconcile the viewport before it calls
        // back: hold the topic mounted until reveal() has run.
        var holdTopic = isTopic ? target : targetTopic;
        var holdKey = typeof topicKey === "function" ? topicKey(holdTopic) : null;
        if (attempt.releaseTarget) { attempt.releaseTarget(); attempt.releaseTarget = null; }
        var release = holdKey !== null && typeof virtualHoldTarget === "function" ? virtualHoldTarget(holdKey) : null;
        attempt.releaseTarget = release;
        var dropHold = function () {
          var fn = release;
          if (!fn) return;
          release = null;
          if (attempt.releaseTarget === fn) attempt.releaseTarget = null;
          fn();
        };
        try {
          window.WsCards.revealTopic(target, function () {
            try {
              if (!active()) return;
              // A target replaced meanwhile is looked up again, once.
              if (target.isConnected === false) {
                if (attempt.revealRetried) return miss();
                attempt.revealRetried = true;
                boardJump(id, opts, attempt);
                return;
              }
              reveal();
            } finally { dropHold(); }
          });
        } catch (err) { dropHold(); throw err; }
      } else reveal();
      return target;
    } finally { if (jumpBatch) BoardViewport.commitUpdate(jumpBatch); }
  }
  function cancelBoardJump() {
    var attempt = boardJump.attempt;
    if (!attempt) return;
    attempt.cancelled = true;
    if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(attempt);
    if (attempt.controller) attempt.controller.abort();
    if (attempt.releaseTarget) { attempt.releaseTarget(); attempt.releaseTarget = null; }
    boardJump.attempt = null;
  }
  function captureBoardHistory() {
    return window.wbHistory ? boardBoxes().reduce(function (all, b) { return all.concat(window.wbHistory.capture(b)); }, []) : null;
  }
  // Native fragments also need to materialize paged panels and open folds.
  // The board's own in-page link handler (form.js) defers to this one while
  // wbBoardJump is set, so a pending update applies and a folded topic
  // unfolds before the target is measured.
  function boardLinkClick(e) {
    var a = e.target.closest && e.target.closest("a[href]");
    if (e.defaultPrevented || !a || !inBoard(a) || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    var href = a.getAttribute("href") || "";
    if (href.charAt(0) !== "#") return;
    if (a.hasAttribute("data-wb-nav") && a.hasAttribute("data-wb-topic")) {
      var selection = window.getSelection && window.getSelection();
      if (selection && !selection.isCollapsed) return;
      e.preventDefault();
      effectJump(a.getAttribute("data-wb-topic"), a.getAttribute("data-wb-nav"));
      return;
    }
    if (!boardJump(href.slice(1))) return;
    e.preventDefault();
    try { window.history.replaceState(null, "", href); } catch (x) {}
  }
  doc.addEventListener("click", boardLinkClick);
  window.wbBoardJump = boardJump;
  onSessionReset(cancelBoardJump);
  onSessionBoot(watchMockupFrames);
  window.addEventListener("pagehide", cancelBoardJump);
  window.addEventListener("popstate", cancelBoardJump);
  doc.addEventListener("close", cancelBoardJump, true);
  doc.addEventListener("visibilitychange", function () { if (doc.hidden) cancelBoardJump(); });
  doc.addEventListener("wbhistoryload", function (e) {
    var el = e.detail && e.detail.root;
    if (!el || !inBoard(el)) return;
    restoreOpen(el);
    mountFrames(el);
    fmtTimes(el);
    sweepOutImgs(el);
    if (window.wbBindBoard) window.wbBindBoard(el);
    if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(el);
    if (window.WsPanelCard && window.WsPanelCard.sync) window.WsPanelCard.sync();
    mermaid([el]);
    math([el]);
  });
  // Topic fragments run through topicJumpFromHash after wbForm and anchorInit.
  function boardFragmentJump() {
    if (!/^#topic-/.test(location.hash)) boardJump(location.hash.slice(1));
  }
  window.addEventListener("hashchange", boardFragmentJump);
  if (location.hash) boardFragmentJump();
  function str(v) { return typeof v === "string" ? v : ""; }
  function num(v) { return typeof v === "number" && isFinite(v) ? v : 0; }
  function frameLink(m) {
    var kind = str(m.kind), href = str(m.href);
    if (kind === "url") { if (!/^https?:\/\//i.test(href)) return null; }
    else if (kind === "attachment") { if (!/^\/s\/[a-z0-9]{1,64}\/attachment\/[0-9a-f]{16}-[1-9][0-9]?\.(png|jpg|gif|webp|txt)$/.test(href)) return null; }
    else if (kind === "file") { if (!/^\/[^\/\\\x00-\x20\x7f][^\\\x00-\x20\x7f]*$/.test(href)) href = ""; }
    else return null;
    var a = doc.createElement("a");
    a.setAttribute("data-wl", kind);
    if (href) a.setAttribute("href", href);
    if (str(m.rel)) a.setAttribute("data-rel", str(m.rel));
    if (str(m.abs)) a.setAttribute("data-abs", str(m.abs));
    if (kind === "file" && m.img === true) a.setAttribute("data-img", "");
    return a;
  }
  // relayHref is the URL the host fetches for a frame's image request
  // ({wbDoc: "img"}): href itself, only when it is on list, the frame
  // element's own data-relay (wswhiteboard framedDoc, which the body's markup
  // cannot reach), and only as this session's image route for an image file
  // name with no other query part than a trailing version (&v=, which the
  // served page adds and the route ignores); "" otherwise.
  function relayHref(list, href) {
    var pre = "/s/" + rid + "/image?path=", path, name;
    if (!rid || !href || typeof href !== "string" || (" " + list + " ").indexOf(" " + href + " ") < 0) return "";
    if (/^\/s\/[a-z0-9]{1,64}\/attachment\/[0-9a-f]{16}-[1-9][0-9]?\.(png|jpg|gif|webp)$/.test(href)) return href;
    name = href.replace(/&v=[0-9a-z.]+$/, "");
    if (name.indexOf(pre) !== 0 || /[\s&#]/.test(name)) return "";
    try { path = decodeURIComponent(name.slice(pre.length).replace(/\+/g, " ")); } catch (x) { return ""; }
    return /\.(avif|bmp|gif|ico|jpe?g|png|svg|webp)$/i.test(path) ? href : "";
  }
  // A generation owns only outstanding URLs. The three slots belong to the
  // page: aborting a fetch cannot release its slot ahead of body settlement.
  var RELAY_ACTIVE_LIMIT = 3, RELAY_QUEUE_LIMIT = 256, RELAY_SUBSCRIBER_LIMIT = 512;
  var relayGeneration = 0, relayCurrent = null, relayActive = 0, relayAborts = 0, relayDrops = 0;
  function relayPaused() { return swapSession.relayPaused || pageHidden(); }
  window.WsImageRelayState = function () {
    return { generation: relayGeneration, paused: !!relayPaused(), active: relayActive,
      queued: relayCurrent ? relayCurrent.queue.size : 0, subscribers: relayCurrent ? relayCurrent.subscribers : 0,
      aborts: relayAborts, drops: relayDrops };
  };
  // Allocate lazily. A swap can precede even the first image, so the
  // admission gate lives on swapSession independently of this cleanup hook.
  function resumeImageRelay() {
    if (!relayCurrent) {
      swapSession.cancelImages = pauseImageRelay;
      relayCurrent = { controller: new AbortController(), jobs: new Map(), queue: new Set(), subscribers: 0 };
    }
    return relayCurrent;
  }
  function pauseImageRelay() {
    var gen = relayCurrent;
    if (!gen) return;
    relayCurrent = null;
    relayGeneration++;
    gen.controller.abort();
    gen.jobs.forEach(function (job) {
      job.listeners.forEach(function (sub) { removeRelaySubscriber(sub, true); });
    });
    gen.jobs.clear();
    gen.queue.clear();
  }
  var relayHidden = false;
  doc.addEventListener("ws-page-visibility", function () {
    if (pageHidden()) { relayHidden = true; pauseImageRelay(); return; }
    if (!relayHidden) return;
    relayHidden = false;
    if (relayPaused()) return;
    // A background tab can return without the shell's pauseDocFrames(false).
    q("iframe.doc-frame[data-relay]").forEach(function (f) {
      if (!f.wbParked && frameShown(f)) postDoc(f, { wbDoc: "size" });
    });
  });
  function removeRelaySubscriber(sub, retry) {
    var job = sub.job, f = sub.frame.deref();
    job.listeners.delete(sub);
    job.gen.subscribers--;
    if (!f) return;
    var owner = f.wbRelay;
    owner.pending.delete(sub);
    if (retry) { delete f.wbRelayAsked[sub.id]; return; }
    // A sandbox can invent IDs indefinitely. Keep only a bounded history of
    // terminal numeric IDs, separate from requests still awaiting a reply.
    owner.done.add(sub.id);
    if (owner.done.size > RELAY_SUBSCRIBER_LIMIT) {
      var oldest = owner.done.values().next().value;
      owner.done.delete(oldest);
      delete f.wbRelayAsked[oldest];
    }
  }
  function dropFrameRelays(f) {
    f.wbRelay.pending.forEach(function (sub) {
      var job = sub.job;
      removeRelaySubscriber(sub, true);
      if (job.listeners.size) return;
      job.gen.queue.delete(job);
      job.gen.jobs.delete(job.key);
      if (job.abort) job.abort();
    });
  }
  function relayOwner(sub) {
    var f = sub.frame.deref(), win = sub.win.deref();
    if (!f || !win || !f.isConnected || f.contentWindow !== win || frameWins.get(win) !== f ||
        f.wbParked || f.hidden || !frameShown(f) || !(inBoard(f) || convoFrame(f) || routerFrame(f)) ||
        !sub.docKey || f.getAttribute("data-doc-key") !== sub.docKey || f.getAttribute("data-doc") !== sub.docKey) return null;
    return relayHref(f.getAttribute("data-relay") || "", sub.href) ? f : null;
  }
  async function fetchRelayImage(job, signal) {
    var href = job.listeners.values().next().value.href;
    var r = await fetch(href, { credentials: "same-origin", redirect: "error", signal: signal });
    var type = (r.headers.get("Content-Type") || "").split(";")[0].trim().toLowerCase();
    if (signal.aborted || !r.ok || r.redirected || !/^image\/[a-z0-9.+-]+$/.test(type)) {
      if (r.body) await r.body.cancel();
      return null;
    }
    return r.blob();
  }
  function startRelayJob(job) {
    var gen = job.gen, ctl = new AbortController();
    job.abort = function () {
      if (ctl.signal.aborted) return;
      relayAborts++;
      ctl.abort();
    };
    gen.controller.signal.addEventListener("abort", job.abort);
    relayActive++;
    function finish(blob, cancelled) {
      gen.controller.signal.removeEventListener("abort", job.abort);
      relayActive--;
      // A last-subscriber eviction can also replace a URL in the same generation.
      if (gen === relayCurrent && gen.jobs.get(job.key) === job) {
        gen.jobs.delete(job.key);
        job.listeners.forEach(function (sub) {
          var f = !cancelled && !relayPaused() && relayOwner(sub);
          if (f && blob) {
            try { postDoc(f, { wbDoc: "img", id: sub.id, blob: blob }); }
            catch (_) { f = null; }
          }
          removeRelaySubscriber(sub, !f);
        });
      }
      drainImageRelay();
    }
    fetchRelayImage(job, ctl.signal).then(finish, function (error) {
      finish(null, error && error.name === "AbortError");
    });
  }
  function drainImageRelay() {
    var gen = relayCurrent;
    while (gen && gen === relayCurrent && relayActive < RELAY_ACTIVE_LIMIT && gen.queue.size && !relayPaused()) {
      var job = gen.queue.values().next().value;
      gen.queue.delete(job);
      job.listeners.forEach(function (sub) {
        if (!relayOwner(sub)) removeRelaySubscriber(sub, true);
      });
      if (job.listeners.size) startRelayJob(job);
      else gen.jobs.delete(job.key);
    }
  }
  // Every opaque-origin subscriber must own the URL independently, even
  // when another document has already started fetching it.
  function relayImage(f, m) {
    var id = m.id, win = f.contentWindow;
    if (!win || !window.fetch || !Number.isSafeInteger(id) || id < 0) return;
    var sub = { frame: new WeakRef(f), win: new WeakRef(win), docKey: m.docKey, id: id, href: m.href };
    if (!relayOwner(sub)) return;
    // Moving an iframe can give the same element a new Window and a fresh
    // sequence of request IDs before the old document's responses arrive.
    var owner = f.wbRelay;
    if (!owner || owner.win.deref() !== win || owner.docKey !== m.docKey) {
      if (owner) dropFrameRelays(f);
      owner = f.wbRelay = { win: sub.win, docKey: m.docKey, pending: new Set(), done: new Set(), drop: dropFrameRelays };
      f.wbRelayAsked = Object.create(null);
    }
    var asked = f.wbRelayAsked;
    if (relayPaused()) { owner.done.delete(id); delete asked[id]; relayDrops++; return; }
    if (asked[id]) return;
    var gen = resumeImageRelay(), url = new URL(m.href, location.href);
    var key = url.pathname + "?" + url.searchParams.toString(), job = gen.jobs.get(key);
    if (gen.subscribers >= RELAY_SUBSCRIBER_LIMIT || (!job && gen.queue.size >= RELAY_QUEUE_LIMIT)) {
      delete asked[id];
      relayDrops++;
      return;
    }
    if (!job) {
      job = { gen: gen, key: key, listeners: new Set() };
      gen.jobs.set(key, job);
      gen.queue.add(job);
    }
    asked[id] = true;
    sub.job = job;
    owner.pending.add(sub);
    job.listeners.add(sub);
    gen.subscribers++;
    drainImageRelay();
  }
  // A frame's height lands in the next frame callback, with every other
  // height reported meanwhile (applyFrameHeights): one host layout for a
  // board's worth of frames rather than one per message. The height it
  // eases from is its set height (style.height), 0 when it has none, as the
  // stylesheet's iframe.doc-frame starts it, so nothing reads layout.
  var frameSizes = new Map(), frameSizeFrame = 0;
  function frameInOverviewPreview(f) {
    return !!(f && window.WsOverview && window.WsOverview.inPreview && window.WsOverview.inPreview(f));
  }
  function queueFrameHeight(f, h) {
    if (shHidden) return;
    frameSizes.set(f, h);
    if (!frameSizeFrame) frameSizeFrame = requestAnimationFrame(applyFrameHeights);
  }
  function applyFrameHeights() {
    if (shHidden) { frameSizes.clear(); frameSizeFrame = 0; return; }
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("frames", "applyFrameHeights") : null;
    var jCount = 0, update = null, kept = null;
    try {
    var batch = frameSizes;
    frameSizes = new Map();
    frameSizeFrame = 0;
    // Every height applies at once, under one capture per actual scroller,
    // including old frames and independent pinned columns. A frame's srcdoc
    // never changes, so its height reports are the rendering of content the
    // board already admitted (late images, fonts, a narrower column), never
    // a pending external change: staging holds those as whole sections.
    // Holding a visible frame's height left a swapped-in frame at 0 px, a
    // blank card, until it fully left the view.
    batch.forEach(function (h, f) {
      if (f.isConnected === false) { batch.delete(f); return; }
      if (Math.abs(Math.ceil(h) - (parseFloat(f.style.height) || 0)) >= 1) f.wbKeep = false;
    });
    if (batch.size && typeof BoardScroll !== "undefined") update = BoardScroll.beginUpdate("frames");
    convoFrameHeights(batch);
    routerFrameHeights(batch);
    kept = batch.size ? boardKeep(Array.from(batch.keys())) : null;
    batch.forEach(function (h, f) {
      var from = parseFloat(f.style.height) || 0, to = Math.ceil(h);
      f.style.height = to + "px";
      if (typeof virtualSyncPendingFrame === "function") {
        var pt = f.closest && f.closest("section.topic[data-wb-pending-frame]");
        if (pt) virtualSyncPendingFrame(pt);
      }
      var wbUnmounted = !!f.wbUnmounted;
      if (wbUnmounted) f.wbUnmounted = false;
      // A frame the bands mounted (wbFirst, mountFrame) resizes its topic
      // by the bands' doing once, when its first height changes it.
      if (f.wbFirst) {
        f.wbFirst = false;
        if (Math.abs(to - from) >= 1) f.wbLanded = true;
      }
      // The first height a frame of a moving board swap reports eases
      // from the height the frame stood at (board motion, slideBoard).
      if (f.wbGrow) {
        f.wbGrow = false;
        var suppressGrow = wbUnmounted || (typeof boardReturnTimer !== "undefined" && !!boardReturnTimer);
        // Resolve before the batch writes, through boardKeep's shared lookup.
        // A capture:false keep here used to re-read layout after each height.
        var s = !suppressGrow && kept && kept.scroller && kept.scroller(f);
        if (s && !s.wbScrollOwner && f.animate && Math.abs(to - from) >= 1) f.animate([{ height: from + "px" }, { height: to + "px" }], { duration: 200, easing: "ease-out" });
      }
      // A frame rendered before a theme switch (a board swap on a stream
      // opened earlier) takes the current theme when it first reports.
      postTheme(f);
    });
    if (kept) kept.h.apply();
    if (update) BoardScroll.applyGeometryDelta("frames");
    jCount = batch.size;
    } finally {
      if (kept && kept.h.end) kept.h.end();
      if (update) BoardScroll.commitUpdate(update);
      batch.forEach(function (_, f) { boardLandingMeasured(f); });
      if (window.WsPanelCard) batch.forEach(function (_, f) { window.WsPanelCard.frameLifecycle(f, false); });
      if (jTok) WsJank.end(jTok, { count: jCount });
    }
  }
  // One bounded scalar snapshot travels with the panel's own frame or
  // placeholder. It cannot address another document or survive its owner.
  function restoreFrameViews(f) {
    f.wbViewRevision = (f.wbViewRevision || 0) + 1;
    postDoc(f, { wbDoc: "view-restore", generation: f.wbMeasureGen,
      revision: f.wbViewRevision, rows: f.wbViewState || [] });
  }
  function frameViewNotice(f) {
    f.wbViewReset = false;
    if (!doc.hidden && !shHidden && window.WsToast) window.WsToast.show(
      doc.documentElement.lang === "ko" ? "업데이트로 일부 보기 선택이 초기화되었습니다." :
        "Some view choices were reset after this update.", { duration: 2600 });
  }
  function receiveFrameViews(f, m) {
    if (!f.isConnected || !f.wbMeasureGen || !f.hasAttribute("data-srcdoc") ||
        f.hasAttribute("data-mockup-src") || !/^entry:e[1-9][0-9]*$/.test(m.docKey) ||
        m.docKey !== "entry:" + f.getAttribute("data-entry") || !f.closest(".entry-panel")) return;
    if (m.wbDoc === "view-ready") {
      if (!f.wbViewRevision) restoreFrameViews(f);
      return;
    }
    if (m.wbDoc === "diagram-ready") {
      // A replacement that removed the last view has no compiler to reply.
      if (f.wbViewRevision || !f.wbViewState) return;
      f.wbViewState = null;
      f.wbViewReset = true;
    } else {
      if (!f.wbViewRevision || m.generation !== f.wbMeasureGen || m.revision !== f.wbViewRevision ||
          !Array.isArray(m.rows) || m.rows.length > 32) return;
      var rows = [];
      for (var i = 0; i < m.rows.length; i++) {
        var row = m.rows[i];
        if (!Array.isArray(row) || row.length !== 6) return;
        var copy = [];
        for (var j = 0; j < row.length; j++) {
          if (typeof row[j] !== "string" || row[j].length > 128) return;
          copy.push(row[j]);
        }
        if (!/^(tab|set|toggle|node|scene|beat)$/.test(copy[2])) return;
        rows.push(copy);
      }
      if (m.reset === true && f.wbViewState) f.wbViewReset = true;
      f.wbViewState = rows.length ? rows : null;
    }
    // The visible document is still interactive during both promotion paints.
    // Superseded pending frames cannot send changes back to their predecessor.
    var next = f.wbOut && f.nextElementSibling;
    if (next && next.wbNext && next.wbOld === f && next.hasAttribute("data-srcdoc")) {
      next.wbViewState = f.wbViewState;
      if (next.wbViewRevision) restoreFrameViews(next);
    }
    if (f.wbViewReset && !f.wbNext && !f.wbOut) frameViewNotice(f);
  }
  window.wbCardFindFrame = { post: postDoc };
  window.addEventListener("message", function (e) {
    var f = docFrame(e.source), m = e.data;
    if (!f || !m || typeof m !== "object") return;
    var key = f.getAttribute("data-doc-key");
    if (!key || m.docKey !== key || f.getAttribute("data-doc") !== key) return;
    // Router card views take the conversation's filter; acts stay chat-only.
    if ((convoFrame(f) || routerFrame(f)) && !convoFrameAllowed(m)) return;
    if (m.wbDoc === "view-state" || m.wbDoc === "view-ready" || (m.wbDoc === "diagram-ready" && f.wbViewState)) {
      receiveFrameViews(f, m);
    } else if (m.wbDoc === "act") {
      if (!convoFrame(f) || !Boolean(navigator.userActivation && navigator.userActivation.isActive === true) ||
          !validWsActMessage(m)) return;
      dispatchWsAct({ action: m.action, params: m.params, label: m.label.trim(), rid: rid });
    } else if (m.wbDoc === "height") {
      var h = num(m.height);
      // A pending frame (frameGraft) keeps the old frame's height: once
      // shown it is asked for its height again.
      if (f.wbNext) { postTheme(f); return; }
      if (h >= 0 && h < 100000) queueFrameHeight(f, h);
      else postTheme(f);
    } else if (m.wbDoc === "mermaid-error") {
      var panel = f.closest(".entry-panel"), entry = f.getAttribute("data-entry");
      if (!panel || !/^p[1-9][0-9]*$/.test(panel.id) || !/^e[1-9][0-9]*$/.test(entry || "") || typeof m.error !== "string") return;
      fetch("/s/" + encodeURIComponent(rid) + "/board/mermaid-error", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ panel: panel.id, entry: entry, error: m.error.split("\n")[0].slice(0, 240) })
      }).catch(function () {});
    } else if (m.wbDoc === "render-error") {
      var renderPanel = f.closest(".entry-panel"), renderEntry = f.getAttribute("data-entry");
      if (!rid || !renderPanel || !/^p[1-9][0-9]{0,15}$/.test(renderPanel.id) || !/^e[1-9][0-9]{0,15}$/.test(renderEntry || "")) return;
      if (typeof m.error !== "string" || !Number.isInteger(m.view) || m.view < 1 || m.view > 1000000) return;
      var reason = m.error.slice(0, 240).split(/[\r\n\u0085\u2028\u2029]/, 1)[0].trim();
      if (!reason) return;
      var report = { panel: renderPanel.id, entry: renderEntry, kind: m.kind, view: m.view, error: reason };
      if (m.kind === "chart") {
        if (!Number.isInteger(m.chart) || m.chart < 1 || m.chart > 1000000) return;
        report.chart = m.chart;
      } else if (m.kind !== "view" || "chart" in m) return;
      fetch("/s/" + encodeURIComponent(rid) + "/board/render-error", {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(report)
      }).catch(function () {});
    } else if (m.wbDoc === "jump") {
      if (typeof m.topic === "string") effectJump(m.topic, str(m.id));
      else boardJump(str(m.id));
    } else if (m.wbDoc === "link") {
      var a = frameLink(m);
      if (!a) return;
      a.wsPreviewOrigin = f.closest("section.topic[data-topic]");
      // A body frame reports a plain click and a keyboard activation alike:
      // a localhost page opens its web card on either, but only while the
      // user is acting (a click in a frame activates this page too), so a
      // body's script cannot open one by posting alone; otherwise its menu
      // offers the card.
      var act = navigator.userActivation;
      if (webLink(a) && act && act.isActive) { window.WsWeb.open({ url: a.href }); return; }
      // In the desktop app a frame's Cmd/Ctrl+click on a file link (mod)
      // previews it, under the same user-activation gate.
      if (m.mod === true && act && act.isActive && desktopPreview(a)) return;
      var r = f.getBoundingClientRect();
      openLinkMenu(a, r.left + num(m.x), r.top + num(m.y));
    } else if (m.wbDoc === "img") {
      relayImage(f, m);
    } else if (m.wbDoc === "sel") {
      if (typeof m.text !== "string" || f.wbNext || !inBoard(f)) return;
      if (cchips) frameMention(f, m.text, num(m.x), num(m.y));
      if (window.WsBoardSelection) window.WsBoardSelection.report(f, m.text);
    } else if (m.wbDoc === "frontend-dump") {
      var da = navigator.userActivation;
      if ((!da || da.isActive) && !shHidden && !f.wbNext && !f.hidden && f.getClientRects().length)
        doc.dispatchEvent(new KeyboardEvent("keydown", { key: "F12", ctrlKey: true, bubbles: true, cancelable: true }));
    } else if (m.wbDoc === "escape") {
      var ea = navigator.userActivation;
      if (!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length) {
        if ((!ea || ea.hasBeenActive) && window.WsCards?.restoreMaxedFrame?.(f)) return;
        if (!ea || ea.isActive) window.WsMiniFrameEmitter?.escape?.();
      }
    } else if (m.wbDoc === "command-modal" || m.wbDoc === "search" || m.wbDoc === "ctrl-space") {
      var sa = navigator.userActivation;
      if ((!sa || sa.isActive) && !shHidden && !f.wbNext && !f.hidden && f.getClientRects().length)
        shCommandMessage({ key: m.wbDoc === "command-modal" ? "command-modal" : m.wbDoc, mode: m.mode, shortcut: m.shortcut });
    } else if (m.wbDoc === "companion") {
      if (!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length) companionShortcut();
    } else if (m.wbDoc === "locks") {
      if (!shHidden && !f.wbNext && !f.hidden && f.getClientRects().length) lkToggle();
    } else if (m.wbDoc === "rail") {
      railKey();
    } else if (m.wbDoc === "overview" || m.wbDoc === "git" || m.wbDoc === "ticketmap" || m.wbDoc === "files") {
      var oa = navigator.userActivation;
      if (!shHidden && (!oa || oa.isActive)) runGlobalShortcut(m.wbDoc);
    } else if (m.wbDoc === "find-open") {
      var fa = navigator.userActivation;
      if ((!fa || fa.isActive) && window.wbCardFind && window.wbCardFind.openFor) window.wbCardFind.openFor(f);
    } else if (m.wbDoc === "find-res") {
      if (window.wbCardFind && window.wbCardFind.onFrameResult) window.wbCardFind.onFrameResult(f, num(m.seq), num(m.count));
    } else if (m.wbDoc === "find-scroll") {
      if (window.wbCardFind && window.wbCardFind.onFrameScroll) window.wbCardFind.onFrameScroll(f, num(m.seq), num(m.top), num(m.height));
    } else if (m.wbDoc === "hover") {
      if (window.wbCardFind && window.wbCardFind.setHoveredFrame) window.wbCardFind.setHoveredFrame(m.on ? f : null, f);
    } else if (m.wbDoc === "wheel") {
      var wdy = num(m.dy), wdx = num(m.dx), wmode = num(m.mode);
      if (Math.abs(wdy) > Math.abs(wdx)) {
        var wheelCol = $("bcol");
        // Forwarded board intent bypasses native inner-scroller filtering.
        if (wheelCol && wheelCol.contains(f)) BoardScroll.input({ type: "wheel", target: wheelCol, deltaY: wdy, deltaX: wdx });
      }
      var gal = window.WsCards && window.WsCards.gallery && window.WsCards.gallery();
      if (gal && gal.contains(f)) {
        if (window.WsCards.onFrameWheel) window.WsCards.onFrameWheel(f, wdy, wdx, wmode);
      } else if (window.WsCards && window.WsCards.onFrameWheel) {
        window.WsCards.onFrameWheel(f, wdy, wdx, wmode);
      }
    } else if (m.wbDoc === "middleclick") {
      var ma = navigator.userActivation, col = $("bcol");
      if (shHidden || !col || !col.contains(f)) return;
      if (f.closest && f.closest("[data-max], .bgal")) return;
      if (root.hasAttribute("data-board-max")) return;
      if (doc.querySelector("#cq-back:not([hidden]), dialog[open], .tpop:not([hidden]), [popover]:popover-open")) return;
      if (ma && !ma.isActive) return;
      if (window.WsOverview && window.WsOverview.toggle) window.WsOverview.toggle();
    }
  });
