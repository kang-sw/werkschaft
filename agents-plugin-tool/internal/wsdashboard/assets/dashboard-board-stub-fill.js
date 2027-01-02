  // stubFill fills the stub t names when its live data-th still matches,
  // checked at install time: a stream update that replaced, stashed or
  // removed the topic while its body queued wins. Returns false, true, or the
  // section to mount (wanted, manual, or near a bounded board).
  function stubFill(t, board) {
    var st = stubSt(), sec = t && boardStubFind(t.name);
    if (!sec || sec.getAttribute("data-th") !== t.hash) return false;
    var tpl = doc.createElement("template");
    tpl.innerHTML = t.html || "";
    var node = tpl.content.firstElementChild;
    if (!node || topicKey(node) !== t.name || tpl.content.childNodes.length !== 1) {
      stubFail(st, sec, t.name, { reason: "invalid_html", httpStatus: 200, hashMatched: true });
      return false;
    }
    boardStubCanon(t.name, t.hash, node);
    stubForget(t.name);
    var wanted = st.want.has(t.name);
    var isManual = !!(st.manual && st.manual.has(t.name));
    if (isManual || wanted) {
      sec.removeAttribute("data-wb-residency-paused");
      var loadBtn = sec.querySelector && sec.querySelector(".wb-residency-load");
      if (loadBtn && loadBtn.parentNode) {
        loadBtn.parentNode.removeChild(loadBtn);
        virtualRefreshTopic(sec);
      }
    }
    st.filled++;
    var outside = !board || !board.contains(sec);
    var willMount = outside || wanted || isManual || (anchorSized.bounded && virtualIsNearNode(sec));
    var installOpts = { generation: BoardViewport.generation(), revision: t.hash, html: t.html, transitionNode: willMount ? node : null };
    if (!board || !board.contains(sec)) {
      if (!sec.hasAttribute("data-overview-live") && !virtualEvictedMeta.has(t.name)) { boardStubDocked(sec, node); st.want.delete(t.name); if (st.manual) st.manual.delete(t.name); if (st.wantImmediate) st.wantImmediate.delete(t.name); return true; }
      sec.removeAttribute("data-wb-stub");
      virtualInstallStub(t.name, node, installOpts);
      vpInvVirtual(t.name);
      return sec;
    }
    sec.removeAttribute("data-wb-stub");
    virtualInstallStub(t.name, node, installOpts);
    if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(t.name);
    return willMount ? sec : true;
  }
  // stubFillList fills list now and reconciles once when anything filled.
  function stubFillList(list) {
    var n = 0, mount = [], board = stubBoard();
    if (!list.length && !stubSt().update) return 0;
    stubBegin();
    list.forEach(function (t) { var r = stubFill(t, board); if (r) { n++; if (r !== true) mount.push(r); } });
    if (n || stubSt().update) stubSettle(mount);
    stubDockSchedule();
    return n;
  }
  // Reconcile in the yielded task against the anchor captured before the fill.
  function stubSettle(mount, full) {
    var st = stubSt(), gen = BoardViewport.generation(), tok = stubSpan("boardStubSettle");
    var pending = st.update;
    st.update = null;
    // The viewport expires synchronous batches at a frame/user-input boundary.
    // Keep its pre-write anchor, but give hydration a fresh synchronous batch.
    var visibleSet = full !== false && typeof virtualCaptureNonFreeVisible === "function" ? virtualCaptureNonFreeVisible() : null;
    var update = BoardScroll.beginUpdate("stub-settle");
    var hydrated = [], immSet = new Set();
    try {
      mount.forEach(function (sec) { stubHydrateMount(st, sec, hydrated, immSet); });
      if (full !== false) virtualReconcile({ full: true, visibleSet: visibleSet });
    } finally {
      if (pending) BoardScroll.commitUpdate(pending);
      BoardScroll.commitUpdate(update);
      stubEnd(tok, { count: mount.length, remaining: st.queue.length, generation: gen, cancelled: !stubCurrent(st, gen), deferred: true, slice: st.settleSlice++, reason: "anchor-reconcile" });
    }
    if (hydrated.length && stubCurrent(st, gen) && typeof virtualHydratePost === "function") {
      virtualHydratePost(hydrated, { deferred: true, immediateSet: immSet });
    }
    if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
    stubSt().filled = 0;
  }
  function stubDequeue(t) { var st = stubSt(); st.queued.delete(t.name); return t; }
  // boardStubInstall fills each stub whose data-th the answer matches: wanted,
  // near and docked ones at once, the rest queued for stubDrain. An answer
  // from a newer render than the page holds is left alone: the stream
  // delivers that render, which replaces the stub. Tasks are the fallback
  // when animation frames are unavailable.
  function boardStubInstall(list) {
    var st = stubSession(), now = [], board = stubBoard();
    var installTok = stubSpan("boardStubInstall"), gen = BoardViewport.generation();
    list.forEach(function (t) {
      var sec = t && boardStubFind(t.name);
      if (!sec || sec.getAttribute("data-th") !== t.hash) return;
      if (st.want.has(t.name) || !board || !board.contains(sec) || virtualIsNearNode(sec)) now.push(t);
      else if (!st.queued.has(t.name)) { st.queued.set(t.name, t); st.queue.push(t); }
      else Object.assign(st.queued.get(t.name), t);
    });
    now.sort(function (a, b) { return Number(st.want.has(b.name)) - Number(st.want.has(a.name)); });
    var t0 = stubNow(), n = 0, mount = [], fillTok = stubSpan("boardStubFill");
    if (now.length) stubBegin();
    now.forEach(function (t, i) {
      if (i > 0 && stubNow() - t0 >= STUB_SLICE_MS) {
        if (!st.queued.has(t.name)) { st.queued.set(t.name, t); st.queue.push(t); }
        else Object.assign(st.queued.get(t.name), t);
        return;
      }
      var r = stubFill(t, board);
      if (r) { n++; if (r !== true) mount.push(r); }
    });
    stubEnd(fillTok, { count: n, remaining: st.queue.length, generation: gen, slice: st.fillSlice++, reason: "install", cancelled: !stubCurrent(st, gen) });
    if (n) stubSettleSchedule(mount);
    else if (st.update) stubSettleSchedule(mount);
    else stubDrainSchedule();
    stubEnd(installTok, { count: n, remaining: st.queue.length, generation: gen });
    return n;
  }
  function stubDrainSchedule() {
    var st = stubSt();
    if (st.drain || st.settle || !st.queue.length) return;
    var gen = BoardViewport.generation();
    st.drain = stubYield(function () {
      if (!stubCurrent(st, gen)) { stubEnd(stubSpan("boardStubFill"), { generation: gen, cancelled: true, reason: "drain" }); return; }
      st.drain = 0; stubDrain();
    });
  }
  // stubDrain fills queued bodies for STUB_SLICE_MS (one at least), then
  // yields to a dedicated settle frame. Full reconciliation runs only for
  // mounted cards and when the queue empties; every slice releases its anchor batch.
  function stubDrain() {
    var st = stubSt(), t0 = stubNow(), mount = [], board = stubBoard(), any = false, count = 0;
    var gen = BoardViewport.generation(), tok = stubSpan("boardStubFill");
    stubBegin();
    while (st.queue.length && (!any || stubNow() - t0 < STUB_SLICE_MS)) {
      var t = stubDequeue(st.queue.shift()), r = stubFill(t, board);
      any = true; if (r) count++;
      if (r && r !== true) mount.push(r);
    }
    stubEnd(tok, { count: count, remaining: st.queue.length, generation: gen, slice: st.fillSlice++, cancelled: !stubCurrent(st, gen), reason: "drain" });
    stubSettleSchedule(mount, !!mount.length || !st.queue.length || !!st.docked.length);
  }
  // stubFlush fills the queued body for a single wanted key k synchronously.
  // Search and jump flows use stubFlushAsync so queued stubs hydrate across
  // budgeted slices with cancellation and brief loading feedback.
  function stubFlush(k) {
    var st = stubSt(), list;
    if (k !== undefined) {
      if (!st.queued.has(k)) return 0;
      list = [stubDequeue(st.queued.get(k))];
      st.queue = st.queue.filter(function (t) { return t.name !== k; });
      return stubFillList(list);
    }
    list = st.queue.splice(0).map(stubDequeue);
    return stubFillList(list);
  }
  function stubAttemptAlive(st, gen, attempt) {
    return stubCurrent(st, gen) && !(attempt && attempt.cancelled);
  }
  function stubFlushAsync(attempt) {
    var st = stubSession(), gen = st.gen;
    if (!st.queue.length && !st.mount.length && !st.post.length && !st.update && !st.reconcile) return Promise.resolve(0);
    // A tail without st.reconcile only sweeps owed chips; the full tail does too.
    if (!st.reconcile) st.tail = null;
    st.reconcile = true;
    var total = st.queue.length + st.mount.length, filled = 0, board = stubBoard();
    stubLoading(true, "0/" + total);
    return new Promise(function (resolve, reject) {
      function done(val) {
        stubLoading(false);
        resolve(val);
      }
      // The ordinary settlement finishes what a stopped flush leaves behind.
      function handOff() { if (stubCurrent(st, gen)) stubSettleResume(st); }
      function step() {
        try { slice(); }
        catch (e) { stubLoading(false); reject(e); handOff(); }
      }
      function slice() {
        if (!stubAttemptAlive(st, gen, attempt)) {
          stubEnd(stubSpan("boardStubFlush"), { count: 0, remaining: st.queue.length + st.mount.length + st.post.length, generation: gen, cancelled: true, deferred: true, slice: st.flushSlice++, reason: "search-jump" });
          handOff();
          done(0);
          return;
        }
        var tok = stubSpan("boardStubFlush"), start = stubNow(), budgetEnd = start + STUB_SLICE_MS, count = 0;
        var pending = st.update;
        st.update = null;
        var postProcessed = 0;
        if (st.post.length && typeof virtualHydratePost === "function") {
          if (pending) { BoardScroll.commitUpdate(pending); pending = null; }
          var prevPost = st.post.splice(0), prevImm = new Set();
          st.postImm.forEach(function (s) { prevImm.add(s); });
          st.postImm.clear();
          var prevOverflow = [];
          postProcessed = virtualHydratePost(prevPost, {
            deferred: true, immediateSet: prevImm, budgetEnd: budgetEnd, overflow: prevOverflow, forceFirst: true
          }) || 0;
          if (prevOverflow.length) stubQueuePost(st, prevOverflow, prevImm);
        }
        var hydrated = [], immSet = new Set();
        if (!st.post.length && (st.queue.length || st.mount.length || stubTailDue(st) || pending)) {
          var update = BoardScroll.beginUpdate("stub-flush");
          try {
            // A cancellation midway leaves the loops, not the function: the
            // check after the commit still settles the promise.
            while (!st.post.length && st.queue.length && stubAttemptAlive(st, gen, attempt) && ((count === 0 && postProcessed === 0) || stubNow() < budgetEnd)) {
              var t = stubDequeue(st.queue.shift()), r = stubFill(t, board);
              if (r) {
                filled++; count++;
                if (r !== true && st.mount.indexOf(r) < 0) st.mount.push(r);
              }
            }
            while (!st.post.length && st.mount.length && stubAttemptAlive(st, gen, attempt) && ((count === 0 && postProcessed === 0) || stubNow() < budgetEnd)) {
              stubHydrateMount(st, st.mount.shift(), hydrated, immSet);
              count++;
            }
            if (!st.post.length && stubAttemptAlive(st, gen, attempt) && !st.queue.length && !st.mount.length) stubSettleTail(st, gen, start, count + postProcessed);
          } finally {
            if (pending) BoardScroll.commitUpdate(pending);
            BoardScroll.commitUpdate(update);
            stubEnd(tok, { count: count, remaining: st.queue.length + st.mount.length + st.post.length, generation: gen, cancelled: !stubAttemptAlive(st, gen, attempt), deferred: true, slice: st.flushSlice++, reason: "search-jump" });
          }
        } else {
          if (pending && window.BoardScroll) BoardScroll.commitUpdate(pending);
          stubEnd(tok, { count: postProcessed, remaining: st.queue.length + st.mount.length + st.post.length, generation: gen, cancelled: !stubAttemptAlive(st, gen, attempt), deferred: true, slice: st.flushSlice++, reason: "search-jump" });
        }
        if (!stubAttemptAlive(st, gen, attempt)) { handOff(); done(0); return; }
        if (hydrated.length && typeof virtualHydratePost === "function") {
          var overflow = [];
          virtualHydratePost(hydrated, {
            deferred: true, immediateSet: immSet, budgetEnd: budgetEnd, overflow: overflow, forceFirst: false
          });
          if (overflow.length) stubQueuePost(st, overflow, immSet);
        }
        if (st.queue.length || st.mount.length || st.post.length || st.tail || st.reconcile) {
          stubLoadingApply(true, filled + "/" + total);
          stubYieldTask(step);
          return;
        }
        stubDockSchedule();
        done(filled);
      }
      step();
    });
  }
  // boardStubWait is the pending fill a jump to id waits for, draining queued
  // stubs incrementally with cancellation and loading feedback, or null when
  // no stub is left to hold it.
  function boardStubWait(attempt) {
    if (attempt && attempt.cancelled) return null;
    var tried = attempt && (attempt.stubTried || (attempt.stubTried = new Set()));
    if (!boardStubs().some(function (s) { return !tried || !tried.has(topicKey(s)); })) return null;
    if (attempt) attempt.stubPending = (attempt.stubPending || 0) + 1;
    var st = stubSession(), gen = st.gen;
    if (st.wait && (!st.waitAttempt || (st.waitAttempt === attempt && !attempt.cancelled))) return st.wait;
    var triedBefore = tried ? tried.size : 0;
    stubLoading(true);
    var pending = boardStubLoadAll(true, tried, true).then(function (n) {
      if (!stubAttemptAlive(st, gen, attempt)) return 0;
      return stubFlushAsync(attempt).then(function (flushed) {
        if (!stubAttemptAlive(st, gen, attempt)) return 0;
        return ((n || 0) + (flushed || 0)) || (tried && tried.size > triedBefore ? 1 : 0);
      });
    }).then(function (res) {
      stubLoading(false);
      return res;
    }, function () {
      stubLoading(false);
      return 0;
    });
    if (!attempt || !st.wait) {
      st.wait = pending;
      st.waitAttempt = attempt || null;
      pending.then(function () { if (st.wait === pending) { st.wait = null; st.waitAttempt = null; } });
    }
    return pending;
  }
  // Explicit search drains distinct candidates incrementally; idle prefetch remains bounded.
  // Its batches leave the chip sweep owed; the last search to end runs it once.
  function boardStubSearch(attempt) {
    attempt = attempt || {};
    var st = stubSession(), gen = st.gen, total = 0, run;
    stubLoading(true);
    st.searches++;
    function drain() {
      if (!stubAttemptAlive(st, gen, attempt)) return Promise.resolve(total);
      var pending = boardStubWait(attempt);
      if (!pending) return Promise.resolve(total);
      return pending.then(function (n) {
        total += n || 0;
        return n && stubAttemptAlive(st, gen, attempt) ? drain() : total;
      });
    }
    // The count is st's own, so a stale search never releases a newer state's.
    function finish() {
      stubLoading(false);
      st.searches--;
      if (stubCurrent(st, gen)) stubSettleResume(st);
      return total;
    }
    try { run = drain(); } catch (e) { run = Promise.reject(e); }
    return run.then(finish, finish);
  }
  // --- one topic for a guarded jump ------------------------------------------
  // attempt is {cancelled, controller}; a cancelled one installs nothing.
  var STUB_TARGET_TRIES = 3, STUB_TARGET_LAG_MS = 400;
  function boardTopicSection(name) {
    return boardQ("section.topic[data-topic]").filter(function (n) {
      return n.getAttribute("data-topic") === name && !n.hasAttribute("data-overview-placeholder");
    })[0] || null;
  }
  // boardTopicFetch reads the named topic alone, apart from the stub batches.
  // It resolves {name, hash, html}, or null when the topic is gone, the read
  // failed or the attempt ended.
  function boardTopicFetch(name, attempt) {
    if (attempt) { attempt.lastStatus = 0; attempt.lastReason = ""; }
    if (!window.fetch || (attempt && attempt.cancelled)) {
      if (attempt && attempt.cancelled) attempt.lastReason = "aborted";
      return Promise.resolve(null);
    }
    return fetch("/s/" + rid + "/board/topics?name=" + encodeURIComponent(name), {
      credentials: "same-origin", signal: attempt.controller ? attempt.controller.signal : undefined
    }).then(function (r) {
      var status = r && typeof r.status === "number" ? r.status : 0;
      if (attempt) attempt.lastStatus = status;
      if (!r.ok) {
        var err = new Error("HTTP " + r.status);
        err.httpStatus = status;
        err.reason = "http_error";
        throw err;
      }
      return r.json();
    }).then(function (ans) {
      return (ans && ans.topics || []).filter(function (t) { return t && t.name === name; })[0] || null;
    }).catch(function (err) {
      if (attempt) {
        if (err && err.name === "AbortError") attempt.lastReason = "aborted";
        else if (err && err.reason === "http_error") attempt.lastReason = "http_error";
        else if (attempt.lastStatus >= 400) attempt.lastReason = "http_error";
        else attempt.lastReason = "network_error";
      }
      return null;
    });
  }
  // boardStubTarget resolves the named topic's section with its body mounted,
  // or null. A stub or evicted body loads by itself: no other stub joins the
  // request. The caller holds the topic (virtualHoldTarget) meanwhile.
  function boardStubTarget(name, attempt) {
    var st = stubSession(), gen = st.gen, tries = 0;
    function mounted() {
      var sec = boardTopicSection(name);
      if (sec && sec.hasAttribute("data-wb-virtual")) virtualHydrate(sec, { immediate: true, manual: true });
      return sec && !sec.hasAttribute("data-wb-virtual") && !sec.hasAttribute("data-wb-stub") ? sec : null;
    }
    function fill(t) {
      var asks = [st.want, st.manual, st.wantImmediate];
      asks.forEach(function (set) { set.add(name); });
      try { if (t) stubFillList([t]); else stubFlush(name); }
      finally { asks.forEach(function (set) { set.delete(name); }); }
      return mounted();
    }
    function step() {
      if (!stubAttemptAlive(st, gen, attempt)) return null;
      var sec = mounted() || (st.queued.has(name) ? fill() : null);
      if (sec || !boardStubFind(name) || tries++ >= STUB_TARGET_TRIES) return sec;
      return boardTopicFetch(name, attempt).then(function (t) {
        if (!t || !stubAttemptAlive(st, gen, attempt)) return null;
        var stub = boardStubFind(name);
        if (!stub || stub.getAttribute("data-th") === t.hash) return stub ? fill(t) : mounted();
        // The answer and the page are one render apart: the stream closes
        // the gap, so read again shortly.
        return new Promise(function (resolve) { setTimeout(resolve, STUB_TARGET_LAG_MS); }).then(step);
      });
    }
    return Promise.resolve(step());
  }
  if (window.WsBoardVirtual) window.WsBoardVirtual.loadStubs = boardStubLoadAll;
  // connected(true) (dashboard-stream.js) is the stream's (re)open; the
  // fragments share one scope, so chaining it here keeps the stream file as is.
  if (typeof connected === "function") {
    var stubConnected = connected;
    connected = function (on) { stubConnected(on); if (on) boardStubStreamOpen(); };
  }
  if (typeof onSessionBoot === "function") onSessionBoot(function () { if (boardStubs().length) boardStubSchedule(0); });
  if (boardStubs().length) boardStubSchedule(0);
