  // --- viewport-first board stubs ---------------------------------------------
  // Far topics start as stubs (data-wb-virtual + data-wb-stub) and fill via
  // /s/<id>/board/topics in priority order (wanted, visible, mounted, outward).
  var stubState;
  var STUB_IDLE_MS = 1200, STUB_RETRY_MS = 2000, STUB_FAILS = 4, STUB_BATCH = 12, STUB_SLICE_MS = 6, STUB_MISS_CAP = 64;
  var STUB_MISS_REASONS = {
    omitted: 1, hash_mismatch: 1, http_error: 1, aborted: 1,
    network_error: 1, circuit_breaker: 1, invalid_html: 1, oversized: 1, unavailable: 1
  };
  function stubNewMissRing() {
    return { buf: new Array(STUB_MISS_CAP), head: 0, len: 0, total: 0, dropped: 0 };
  }
  function stubMissReset(st) {
    if (st) st.missRing = stubNewMissRing();
  }
  function stubMissRecord(st, reason, httpStatus, hashMatched, retryCount, failed) {
    if (!st) return;
    var ring = st.missRing || (st.missRing = stubNewMissRing());
    var r = typeof reason === "string" && STUB_MISS_REASONS[reason] ? reason : "unavailable";
    var status = typeof httpStatus === "number" && !isNaN(httpStatus) && httpStatus !== Infinity && httpStatus !== -Infinity ? httpStatus : 0;
    var retries = typeof retryCount === "number" && retryCount >= 0 ? retryCount : 0;
    ring.buf[ring.head] = {
      t: Math.round(stubNow()),
      reason: r,
      httpStatus: status,
      hashMatched: !!hashMatched,
      retryCount: retries,
      failed: !!failed
    };
    ring.head = (ring.head + 1) % STUB_MISS_CAP;
    if (ring.len < STUB_MISS_CAP) ring.len++;
    else ring.dropped++;
    ring.total++;
  }
  function stubMissSnapshot(st) {
    var ring = st && st.missRing;
    if (!ring) return { cap: STUB_MISS_CAP, total: 0, dropped: 0, entries: [] };
    var entries = new Array(ring.len), start = ring.len < STUB_MISS_CAP ? 0 : ring.head;
    for (var i = 0; i < ring.len; i++) {
      var e = ring.buf[(start + i) % STUB_MISS_CAP];
      entries[i] = { t: e.t, reason: e.reason, httpStatus: e.httpStatus, hashMatched: e.hashMatched, retryCount: e.retryCount, failed: e.failed };
    }
    return { cap: STUB_MISS_CAP, total: ring.total, dropped: ring.dropped, entries: entries };
  }
  function stubWarnOnce(reason, httpStatus, retryCount) {
    if (typeof console !== "undefined" && console && typeof console.warn === "function") {
      console.warn("[board-stub] unavailable reason=" + (STUB_MISS_REASONS[reason] ? reason : "unavailable") + " status=" + (httpStatus || 0) + " retries=" + (retryCount || 0));
    }
  }
  function stubSt() {
    return stubState || (stubState = { gen: null, fillSlice: 0, settleSlice: 0, dockSlice: 0, flushSlice: 0, loading: 0, want: new Set(), wantImmediate: new Set(), manual: new Set(), unavailable: new Map(), bgMismatch: new Map(), recovery: new Map(), load: null, wait: null, waitAttempt: null, idle: false, idleTimer: 0, idleCb: 0, idleSeq: 0, wantDirty: false, fails: 0, queue: [], queued: new Map(), drain: 0, filled: 0, mount: [], post: [], postImm: new Set(), docked: [], settle: false, reconcile: false, flow: false, tail: null, update: null, dockQueued: false, searches: 0, chips: false, sliceEnd: 0, missRing: null });
  }
  function stubCancelIdle(st) {
    if (!st) return;
    st.idleSeq = (st.idleSeq || 0) + 1;
    if (st.idleTimer) { clearTimeout(st.idleTimer); st.idleTimer = 0; }
    if (st.idleCb && typeof window.cancelIdleCallback === "function") { window.cancelIdleCallback(st.idleCb); st.idleCb = 0; }
    st.idle = false;
  }
  function stubClearRecovery() {
    if (!stubState) return;
    stubState.recovery.forEach(function (_, k) { stubForget(k); });
    if (stubState.bgMismatch) stubState.bgMismatch.clear();
  }
  function stubSessionReset() {
    if (!stubState) return;
    var st = stubState;
    stubClearRecovery();
    stubCancelIdle(st);
    if (st.drain && typeof cancelAnimationFrame === "function") cancelAnimationFrame(st.drain);
    if (st.loading) stubLoadingApply(false);
    stubState = undefined;
  }
  if (typeof onSessionReset === "function") onSessionReset(stubSessionReset);
  function stubLoadingHost() { return stubBoard() || (doc && doc.documentElement) || null; }
  function stubLoadingApply(active, detail) {
    var host = stubLoadingHost();
    if (!host || !host.setAttribute) return;
    if (active) {
      host.setAttribute("data-wb-stub-loading", detail || "1");
      host.setAttribute("aria-busy", "true");
    } else {
      host.removeAttribute("data-wb-stub-loading");
      host.removeAttribute("aria-busy");
    }
  }
  function stubLoading(on, detail) {
    var st = stubSt();
    if (on) {
      st.loading++;
      stubLoadingApply(true, detail);
    } else if (st.loading > 0) {
      st.loading--;
      if (!st.loading) stubLoadingApply(false);
    }
  }
  // The viewport owner is initialized later in the bundle. Bind generation
  // when work starts, and drop queues retained across a board-only reset.
  function stubSession() {
    var st = stubSt(), gen = BoardViewport.generation();
    if (st.gen !== null && st.gen !== gen) {
      stubClearRecovery();
      stubCancelIdle(st);
      if (st.loading) stubLoadingApply(false);
      stubState = undefined;
      st = stubSt();
    }
    st.gen = gen;
    return st;
  }
  // Dump probes must never start a session or disclose keys or revisions.
  window.WsBoardStubAvailability = function (topics) {
    var st = stubState, active = !!(st && st.gen === BoardViewport.generation()), count = 0;
    var flags = Array.prototype.map.call(topics, function (s) {
      var missing = !!(active && s.hasAttribute("data-wb-stub") &&
        st.unavailable.get(topicKey(s)) === s.getAttribute("data-th"));
      if (missing) count++;
      return missing;
    });
    return { unavailable: count, flags: flags, stubMiss: stubMissSnapshot(active ? st : null) };
  };
  function boardStubs() {
    return doc.querySelectorAll ? Array.prototype.slice.call(doc.querySelectorAll("section.topic[data-wb-stub]")) : [];
  }
  function stubNow() { return typeof performance !== "undefined" && performance.now ? performance.now() : Date.now(); }
  function stubSpan(op) { return typeof WsJank !== "undefined" && WsJank ? WsJank.begin("board", op, true) : null; }
  function stubEnd(tok, meta) { if (tok) WsJank.end(tok, meta); }
  function stubCurrent(st, gen) { return stubState === st && BoardViewport.generation() === gen; }
  function stubYieldTask(fn) {
    if (window.MessageChannel) {
      var channel = new window.MessageChannel();
      channel.port1.onmessage = function () { channel.port1.close(); channel.port2.close(); fn(); };
      channel.port2.postMessage(null);
      return 1;
    }
    return setTimeout(fn, 0);
  }
  function stubYield(fn) {
    if (window.requestAnimationFrame) return window.requestAnimationFrame(fn);
    return stubYieldTask(fn);
  }
  function stubBegin() {
    var st = stubSt();
    if (!st.update) st.update = BoardScroll.beginUpdate("stub-fill");
  }
  // Keep the pre-write anchor until the yielded reconciliation commits it.
  // Budget per-topic virtualHydrate() work in STUB_SLICE_MS frames and
  // coalesce virtualReconcile({ full: true }) until the settle queue drains.
  function stubSettleSchedule(mount, full) {
    var st = stubSt(), gen = BoardViewport.generation();
    if (mount && mount.length) {
      for (var i = 0; i < mount.length; i++) {
        if (st.mount.indexOf(mount[i]) < 0) st.mount.push(mount[i]);
      }
    }
    if ((mount && mount.length) || full !== false) st.tail = null;
    st.reconcile = st.reconcile || full !== false;
    if (st.settle) return;
    st.settle = true;
    stubYield(function () {
      if (!stubCurrent(st, gen)) { stubEnd(stubSpan("boardStubSettle"), { generation: gen, cancelled: true }); return; }
      st.settle = false;
      stubSettleSlice(st, gen);
      if (!stubCurrent(st, gen)) return;
      // A tail waits for queued fills and the load, whose ends reschedule it.
      if (st.mount.length || st.post.length || (stubTailDue(st) && !st.queue.length && !st.load)) { stubSettleSchedule([], false); return; }
      stubDockSchedule();
      stubDrainSchedule();
    });
  }
  // Chips owed by a finished reconcile wait while any search still fills stubs.
  function stubTailDue(st) { return st.reconcile || (st.chips && !st.searches); }
  // stubSettleResume reschedules settlement left without a frame: by a
  // cancelled flush, a load that installed nothing, or the last search ending.
  function stubSettleResume(st) {
    if (st.settle || st.drain) return;
    if (st.queue.length || st.mount.length || st.post.length || stubTailDue(st)) stubSettleSchedule([], false);
  }
  function stubQueuePost(st, items, immSet) {
    if (!items || !items.length) return;
    for (var i = 0; i < items.length; i++) {
      var s = items[i];
      if (!s) continue;
      if (st.post.indexOf(s) < 0) st.post.push(s);
      if (immSet && immSet.has(s)) st.postImm.add(s);
    }
  }
  function stubHydrateMount(st, sec, hydrated, immSet) {
    var k = typeof topicKey === "function" ? topicKey(sec) : null;
    var isManual = !!(st.manual && k !== null && st.manual.has(k));
    var isWanted = !!(st.want && k !== null && st.want.has(k));
    var isImm = isManual || !!(st.wantImmediate && k !== null && st.wantImmediate.has(k));
    if (!isManual && !isWanted && window.wsResidencyLedger && !window.wsResidencyLedger.canAutoExpand("board") &&
        sec && sec.hasAttribute && !sec.hasAttribute("data-overview-live") &&
        (typeof virtualIsItemExempt !== "function" || typeof virtualDescribeFlags !== "function" || !virtualIsItemExempt(virtualDescribeFlags(sec), sec))) {
      if (typeof boardResidencyPaused === "function") boardResidencyPaused(sec, true);
      return;
    }
    var hydOpts = isManual ? { deferPost: true, manual: true, immediate: true } : isImm ? { deferPost: true, immediate: true } : { deferPost: true };
    if (virtualHydrate(sec, hydOpts)) {
      hydrated.push(sec);
      if (isImm) immSet.add(sec);
    }
    if (k !== null && st.wantImmediate) st.wantImmediate.delete(k);
    if (sec && sec.hasAttribute && sec.hasAttribute("data-overview-live") && window.WsOverview && window.WsOverview.onStubFilled) window.WsOverview.onStubFilled(sec);
  }
  function stubSettleSlice(st, gen) {
    if (!st.mount.length && !st.post.length && !stubTailDue(st) && !st.update) return;
    var tok = stubSpan("boardStubSettle"), start = stubNow(), budgetEnd = start + STUB_SLICE_MS, count = 0;
    var pending = st.update;
    st.update = null;
    // Drain deferred post-hydration sections from an earlier slice before
    // mounting more topics so residency ledger updates precede new mounts.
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
    if (!stubCurrent(st, gen)) {
      if (pending) BoardScroll.commitUpdate(pending);
      stubEnd(tok, { count: postProcessed, remaining: st.mount.length + st.post.length + st.queue.length, generation: gen, cancelled: true, deferred: true, slice: st.settleSlice++, reason: "anchor-reconcile" });
      return;
    }
    // The viewport expires synchronous batches at a frame/user-input boundary.
    // Keep its pre-write anchor, but give hydration a fresh synchronous batch.
    var hydrated = [], immSet = new Set();
    if (!st.post.length && (st.mount.length || stubTailDue(st) || pending)) {
      var update = BoardScroll.beginUpdate("stub-settle");
      try {
        while (st.mount.length && ((count === 0 && postProcessed === 0) || stubNow() < budgetEnd)) {
          if (!stubCurrent(st, gen)) return;
          stubHydrateMount(st, st.mount.shift(), hydrated, immSet);
          count++;
        }
        if (!stubCurrent(st, gen)) return;
        if (!st.mount.length && !st.post.length && !st.queue.length && !st.load) stubSettleTail(st, gen, start, count + postProcessed);
      } finally {
        if (pending) BoardScroll.commitUpdate(pending);
        BoardScroll.commitUpdate(update);
        stubEnd(tok, { count: count, remaining: st.mount.length + st.post.length + st.queue.length, generation: gen, cancelled: !stubCurrent(st, gen), deferred: true, slice: st.settleSlice++, reason: "anchor-reconcile" });
      }
    } else {
      if (pending) BoardScroll.commitUpdate(pending);
      stubEnd(tok, { count: postProcessed, remaining: st.mount.length + st.post.length + st.queue.length, generation: gen, cancelled: !stubCurrent(st, gen), deferred: true, slice: st.settleSlice++, reason: "anchor-reconcile" });
    }
    if (hydrated.length && stubCurrent(st, gen) && typeof virtualHydratePost === "function") {
      var overflow = [];
      virtualHydratePost(hydrated, {
        deferred: true, immediateSet: immSet, budgetEnd: budgetEnd, overflow: overflow, forceFirst: false
      });
      if (overflow.length) stubQueuePost(st, overflow, immSet);
    }
  }
  function* stubTailSteps(st) {
    yield* virtualReconcile({ full: true, resumable: true });
    yield* stubChipSteps(st);
  }
  // stubChipSteps sweeps the update chips within the slice that resumes it.
  // st.chips stays owed until a sweep completes, so a tail dropped midway or a
  // search (which would repeat the sweep per batch) leaves it for a later one.
  function* stubChipSteps(st) {
    if (typeof wbUpdateSyncSteps !== "function") return;
    st.chips = true;
    var steps = wbUpdateSyncSteps(undefined, function () { return stubNow() < st.sliceEnd; });
    while (!st.searches) {
      if (steps.next().done) { st.chips = false; return; }
      yield;
    }
  }
  function stubSettleTail(st, gen, start, count) {
    st.sliceEnd = start + STUB_SLICE_MS;
    if (!st.tail && stubTailDue(st)) st.tail = st.reconcile ? stubTailSteps(st) : stubChipSteps(st);
    while (st.tail && (count === 0 || stubNow() - start < STUB_SLICE_MS)) {
      if (!stubCurrent(st, gen)) return;
      var next = st.tail.next();
      count++;
      if (next.done) {
        st.tail = null; st.reconcile = false; st.filled = 0;
        if (st.flow) { st.flow = false; boardStubLoadAll(); }
      }
    }
  }
  function stubDockSchedule() {
    var st = stubSt(), gen = BoardViewport.generation();
    if (st.dockQueued || !st.docked.length) return;
    st.dockQueued = true;
    stubYield(function () {
      var tok = stubSpan("boardStubDocked"), count = 0, start = stubNow();
      try {
        if (!stubCurrent(st, gen)) return;
        st.dockQueued = false;
        var update = BoardScroll.beginUpdate("stub-docked");
        try {
          while (st.docked.length && (count === 0 || stubNow() - start < STUB_SLICE_MS)) {
            if (!stubCurrent(st, gen)) return;
            var next = st.docked.shift(), sec = next.sec;
            count++;
            if (sec.isConnected !== false && topicSeen(sec) === next.hash && !sec.hasAttribute("data-wb-stub")) {
              if (typeof mountFrames === "function") mountFrames(sec);
            }
          }
        } finally { BoardScroll.commitUpdate(update); }
      } finally { stubEnd(tok, { count: count, remaining: st.docked.length, generation: gen, cancelled: !stubCurrent(st, gen), deferred: true, slice: st.dockSlice++, reason: "docked-frames" }); }
      stubDockSchedule();
    });
  }
  // Keep one revision per key. A replaced section (even at the same
  // revision) must not inherit a timer or an invisible failure control.
  function stubForget(k) {
    var st = stubState, r = st && st.recovery.get(k);
    if (!st) return;
    st.unavailable.delete(k);
    if (st.bgMismatch) st.bgMismatch.delete(k);
    if (!r) return;
    st.recovery.delete(k);
    if (r.timer) clearTimeout(r.timer);
    var sec = r.ref.deref();
    if (!sec || !sec.hasAttribute("data-wb-stub-failed")) return;
    sec.removeAttribute("data-wb-stub-failed");
    var btn = sec.querySelector(".wb-residency-load");
    if (btn) { btn.parentNode.removeChild(btn); virtualRefreshTopic(sec); }
  }
  function stubRevision(st, sec, k) {
    var r = st.recovery.get(k);
    if (r && (r.ref.deref() !== sec || r.hash !== sec.getAttribute("data-th"))) {
      stubForget(k);
      return null;
    }
    return r;
  }
  function stubRecovery(st, sec, k) {
    var r = stubRevision(st, sec, k);
    if (!r) {
      r = { ref: new WeakRef(sec), hash: sec.getAttribute("data-th"), attempts: 0 };
      st.recovery.set(k, r);
    }
    return r;
  }
  function stubVisible(sec) {
    if (doc.hidden || virtualExcluded(sec)) return false;
    var info = BoardViewport.windowInfo(), i = info.active ? info.indexOf(sec) : -1;
    return i >= 0 ? i >= info.visStart && i <= info.visEnd : virtualIsNearNode(sec);
  }
  function stubFail(st, sec, k, info) {
    var r = stubRecovery(st, sec, k);
    if (r.timer) { clearTimeout(r.timer); r.timer = 0; }
    st.unavailable.set(k, r.hash);
    // Reopening Quick Look sets aria-busy again even for a stopped stub.
    if (sec.hasAttribute("data-overview-live") && window.WsOverview && window.WsOverview.onStubFilled)
      window.WsOverview.onStubFilled(null);
    if (sec.hasAttribute("data-wb-stub-failed")) return;
    sec.setAttribute("data-wb-stub-failed", "1");
    var reason = info && info.reason ? info.reason : "unavailable";
    var httpStatus = info && typeof info.httpStatus === "number" ? info.httpStatus : 0;
    var hashMatched = !!(info && info.hashMatched);
    if (!(info && info.recorded)) stubMissRecord(st, reason, httpStatus, hashMatched, r.attempts, true);
    if (!(info && info.quiet)) stubWarnOnce(reason, httpStatus, r.attempts);
    boardResidencyPaused(sec, false);
  }
  function stubFlowFailure(sec, k, info) {
    var st = stubState;
    if (st && st.fails >= STUB_FAILS && !virtualTargets.has(k) && !st.queued.has(k) &&
        !sec.hasAttribute("data-wb-stub-failed") && !st.recovery.get(k)?.loading && !virtualExcluded(sec))
      stubFail(st, sec, k, info || { reason: "circuit_breaker" });
  }
  function stubAfterHold(sec) {
    if (!sec || !sec.hasAttribute("data-wb-stub")) return;
    var k = topicKey(sec), meta = virtualEvictedMeta.get(k);
    // A cancelled jump may never have fetched this offscreen topic.
    if (meta && meta.oversized === sec.getAttribute("data-th")) stubFail(stubSession(), sec, k, { reason: "oversized" });
    else if (stubVisible(sec)) boardStubWant(sec);
  }
  // An omitted or stale answer is transient only for a wanted stub.
  // Keep background hash_mismatch out of st.unavailable so scrolling to a
  // churning topic still triggers a real fetch without refetch storms.
  function stubMiss(st, sec, k, info) {
    var r = stubRecovery(st, sec, k);
    var reason = info && info.reason ? info.reason : "omitted";
    var httpStatus = info && typeof info.httpStatus === "number" ? info.httpStatus : 0;
    var hashMatched = !!(info && info.hashMatched);
    var isWanted = st.want.has(k);
    if (!isWanted && reason === "hash_mismatch" && !virtualTargets.has(k)) {
      if (!st.bgMismatch) st.bgMismatch = new Map();
      st.bgMismatch.set(k, r.hash);
      stubMissRecord(st, reason, httpStatus, hashMatched, r.attempts, false);
      return;
    }
    st.unavailable.set(k, r.hash);
    if (!isWanted || virtualTargets.has(k)) {
      stubMissRecord(st, reason, httpStatus, hashMatched, r.attempts, false);
      return;
    }
    if (++r.attempts >= STUB_FAILS) {
      stubFail(st, sec, k, { reason: reason, httpStatus: httpStatus, hashMatched: hashMatched });
      return;
    }
    stubMissRecord(st, reason, httpStatus, hashMatched, r.attempts, false);
    function retry() {
      if (!stubCurrent(st, st.gen) || st.recovery.get(k) !== r) return;
      var live = boardStubFind(k);
      if (!live || !stubRevision(st, live, k)) { stubForget(k); return; }
      if (virtualTargets.has(k) || !st.want.has(k) || !stubVisible(live) || st.fails >= STUB_FAILS) {
        stubFail(st, live, k, { reason: st.fails >= STUB_FAILS ? "circuit_breaker" : reason, httpStatus: httpStatus, hashMatched: hashMatched }); return;
      }
      if (st.load) { st.load.then(retry); return; }
      r.timer = 0;
      // The next batch may be full. Keep checking visibility until selected.
      r.retryDue = true;
      st.unavailable.delete(k);
      boardStubLoadAll();
    }
    r.timer = setTimeout(retry, STUB_RETRY_MS * r.attempts);
  }
  // A stopped loader stays stopped. Only the clicked key may cross the
  // circuit breaker, even when other manual or wanted stubs are pending.
  function stubLoadStopped(st, sec, k) {
    var r = stubRecovery(st, sec, k), attempt = {};
    r.loading = true;
    boardTopicFetch(k, attempt).then(function (t) {
      if (!stubCurrent(st, st.gen) || st.recovery.get(k) !== r) return;
      r.loading = false;
      if (boardStubFind(k) !== sec || sec.getAttribute("data-th") !== r.hash) { stubForget(k); return; }
      if (!t || t.hash !== r.hash) {
        var reason = attempt.lastReason || (t ? "hash_mismatch" : "omitted");
        stubFail(st, sec, k, { reason: reason, httpStatus: attempt.lastStatus || 0, hashMatched: false });
      }
      else boardStubInstall([t]);
    });
  }
  // boardStubWant asks for sec's body now; virtualHydrate calls it for a stub.
  // A body already waiting in the paced queue installs on the next microtask,
  // outside the virtualization pass that asked.
  function boardStubWant(sec, opts) {
    var k = sec && topicKey(sec), st = stubSession();
    if (k === null || k === undefined) return;
    var manual = !!(opts && opts.manual), r = stubRevision(st, sec, k);
    if (r && r.loading) return;
    if (manual) stubForget(k);
    else if (!st.queued.has(k) && st.unavailable.get(k) === sec.getAttribute("data-th")) {
      if (!r || !r.timer) stubFail(st, sec, k, { reason: "unavailable" });
      return;
    }
    if (st.bgMismatch) st.bgMismatch.delete(k);
    if (manual && st.manual) st.manual.add(k);
    if (opts && opts.immediate && st.wantImmediate) st.wantImmediate.add(k);
    st.want.add(k);
    if (st.queued.has(k)) {
      var gen = BoardViewport.generation();
      Promise.resolve().then(function () { if (stubCurrent(st, gen)) stubFlush(k); });
    }
    else if (st.fails >= STUB_FAILS) {
      if (manual) stubLoadStopped(st, sec, k);
      else stubFail(st, sec, k, { reason: "circuit_breaker" });
    } else {
      st.wantDirty = true;
      if (!st.load) {
        stubCancelIdle(st);
        boardStubLoadAll();
      }
    }
  }
  // stubOrder prioritizes wanted stubs, then BoardViewport visible/mounted
  // membership, then outward distance from the viewport reading index (never
  // selection).
  function stubOrder(names) {
    var st = stubSt(), board = typeof region === "function" ? region("board") : null, at = new Map(), a = 0;
    var info = BoardViewport.windowInfo(), live = info.active;
    var all = info.list.length ? info.list : (board && board.querySelectorAll ? board.querySelectorAll("section.topic[data-topic]") : []);
    for (var i = 0; i < all.length; i++) { var tk = topicKey(all[i]); if (tk !== null) at.set(tk, i); }
    if (live && info.anchorIdx >= 0) a = info.anchorIdx;
    else {
      var sv = null; try { sv = window.sessionStorage.getItem(ANCHOR_STORE); } catch (e) { /* storage unavailable */ }
      if (sv && sv.indexOf("t:") === 0 && at.has(sv.slice(2))) a = at.get(sv.slice(2));
    }
    return names.map(function (n, j) {
      var idx = at.has(n) ? at.get(n) : -1;
      var d = st.want.has(n) ? -4 : idx < 0 ? -3 : live && idx >= info.visStart && idx <= info.visEnd ? -2 : live && idx >= info.start && idx <= info.end ? -1 : Math.abs(idx - a);
      return { n: n, j: j, d: d };
    }).sort(function (x, y) { return x.d - y.d || x.j - y.j; }).map(function (x) { return x.n; });
  }
  function boardStubSchedule(delay) {
    var st = typeof BoardViewport !== "undefined" && BoardViewport ? stubSession() : stubSt();
    if (st.idle || st.load || st.fails >= STUB_FAILS) return;
    st.idle = true;
    var seq = st.idleSeq = (st.idleSeq || 0) + 1;
    st.idleTimer = setTimeout(function () {
      if (stubState !== st || st.idleSeq !== seq) return;
      st.idleTimer = 0;
      var run = function () {
        if (stubState !== st || st.idleSeq !== seq) return;
        st.idleCb = 0;
        st.idle = false;
        boardStubLoadAll();
      };
      if (typeof window.requestIdleCallback === "function") st.idleCb = window.requestIdleCallback(run, { timeout: STUB_IDLE_MS }) || 0;
      else run();
    }, delay || 0);
  }
  // A resumable reconcile still has prune and update steps to run.
  // Starting a fetch inside it would stall that tail until the response.
  function boardStubFlow() {
    var st = stubSession();
    if (st.tail || st.load || st.queue.length || st.mount.length || st.post.length || st.settle) st.flow = true;
    else boardStubLoadAll();
  }
  // boardStubLoadAll fetches one batch of stub bodies and resolves
  // to the count filled; a request in flight is shared. After STUB_FAILS
  // failures in a row (an older daemon without the route answers 404) it
  // stops until the stream opens again (boardStubStreamOpen). A stub whose
  // body already waits in the paced queue is not fetched again.
  // Only visible cold overflow in flow mode can automatically reload
  // evicted bodies. Ordinary LRU entries stay demand-only.
  function boardStubLoadAll(includeEvicted, tried, manual) {
    var st = stubSession();
    if (st.load) return st.load;
    if (st.fails >= STUB_FAILS) {
      if (window.WsOverview && window.WsOverview.onStubFilled) window.WsOverview.onStubFilled(null);
      return Promise.resolve(0);
    }
    if (st.wantDirty || manual || includeEvicted) stubCancelIdle(st);
    st.wantDirty = false;
    var candidates = new Set(), overflow = [];
    var flow = !includeEvicted && virtualEvictedMeta.size && !BoardViewport.bounded() &&
      !(typeof boardRevealHidden === "function" && boardRevealHidden());
    var settling = flow && (st.queue.length || st.mount.length || st.post.length || st.settle || st.tail);
    var paused = window.wsResidencyLedger && !window.wsResidencyLedger.canAutoExpand("board");
    boardStubs().forEach(function (s) {
      var k = topicKey(s);
      if (virtualTargets.has(k)) return;
      var r = stubRevision(st, s, k);
      if (r && r.retryDue && !st.unavailable.has(k) && !stubVisible(s)) { stubFail(st, s, k, { reason: "unavailable" }); return; }
      var automatic = !includeEvicted && !st.want.has(k) && !st.manual.has(k);
      if (automatic && paused) {
        if (!s.hasAttribute("data-wb-residency-paused")) boardResidencyPaused(s, true);
        return;
      }
      var hash = s.getAttribute("data-th");
      if (k === null || st.unavailable.get(k) === hash ||
          (automatic && st.bgMismatch && st.bgMismatch.get(k) === hash) ||
          (tried && tried.has(k)) || st.queued.has(k)) return;
      // Defer background work as a unit, including ordinary page stubs
      // sharing the batch. Navigation and manual requests can go first.
      if (automatic && settling) { st.flow = true; return; }
      var meta = virtualEvictedMeta.get(k);
      if (automatic && meta) {
        if (flow && overflow.length < STUB_BATCH && meta.excluded && !virtualExcluded(s) &&
            meta.oversized !== hash) overflow.push(k);
        return;
      }
      candidates.add(k);
    });
    var names = candidates.size ? stubOrder(Array.from(candidates)).concat(overflow).slice(0, STUB_BATCH) : overflow;
    if (!names.length || !window.fetch) return Promise.resolve(0);
    if (manual && st.manual) names.forEach(function (k) { if (st.want.has(k) || (!includeEvicted && !st.want.size)) st.manual.add(k); });
    if (tried) names.forEach(function (k) { tried.add(k); });
    var requested = new Map(names.map(function (k) {
      var sec = boardStubFind(k), r = st.recovery.get(k);
      if (r) r.retryDue = false;
      return [k, { ref: new WeakRef(sec), hash: sec.getAttribute("data-th") }];
    }));
    var vpGen = BoardViewport.generation(), httpStatus = 0;
    var url = "/s/" + rid + "/board/topics?" + names.map(function (n) { return "name=" + encodeURIComponent(n); }).join("&");
    st.load = fetch(url, { credentials: "same-origin" }).then(function (r) {
      httpStatus = r && typeof r.status === "number" ? r.status : 0;
      if (!r.ok) {
        var err = new Error("HTTP " + r.status);
        err.httpStatus = httpStatus;
        err.reason = "http_error";
        throw err;
      }
      return r.json();
    }).then(function (ans) {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0; // a swap or reset superseded this answer
      st.load = null; st.fails = 0;
      var seen = new Map();
      var list = (ans && Array.isArray(ans.topics) ? ans.topics : []).filter(function (t) {
        if (!t || typeof t.name !== "string") return false;
        var req = requested.get(t.name);
        if (!req) return false;
        seen.set(t.name, t);
        var sec = req.ref.deref();
        if (!sec || req.matched || req.hash !== t.hash || sec.isConnected === false || sec.getAttribute("data-th") !== req.hash ||
            !sec.hasAttribute("data-wb-stub")) return false;
        req.matched = true;
        return true;
      });
      requested.forEach(function (req, k) {
        if (req.matched) return;
        var sec = boardStubFind(k);
        if (sec && sec === req.ref.deref() && sec.getAttribute("data-th") === req.hash) {
          var got = seen.get(k);
          var reason = got && got.hash !== req.hash ? "hash_mismatch" : "omitted";
          stubMiss(st, sec, k, { reason: reason, httpStatus: httpStatus, hashMatched: false });
        }
      });
      var n = boardStubInstall(list);
      // A wholly missing or stale batch has no install to resume the flow.
      if ((flow || st.flow) && !st.queue.length && !st.settle) stubSettleSchedule([]);
      stubSettleResume(st);
      // Continue past this batch without racing a held jump or a backoff.
      // Any newly arrived or remaining eligible wanted stub wakes immediately.
      var wantPending = false, hasMore = false;
      boardStubs().forEach(function (s) {
        if (wantPending) return;
        var k = topicKey(s), req = requested.get(k), hash = s.getAttribute("data-th");
        var eligible = (!req || req.hash !== hash || req.ref.deref() !== s) && !virtualTargets.has(k) &&
          st.unavailable.get(k) !== hash &&
          (st.want.has(k) || !st.bgMismatch || st.bgMismatch.get(k) !== hash) &&
          (!virtualEvictedMeta.has(k) || st.want.has(k)) && !st.queued.has(k);
        if (!eligible) return;
        hasMore = true;
        if (st.want.has(k)) wantPending = true;
      });
      if (wantPending) boardStubLoadAll();
      else {
        st.wantDirty = false;
        if (hasMore) boardStubSchedule(0);
      }
      return n;
    }, function (err) {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0;
      st.load = null;
      var isAbort = !!(err && err.name === "AbortError");
      var errStatus = err && typeof err.httpStatus === "number" ? err.httpStatus : httpStatus;
      var errReason = isAbort ? "aborted" : (err && err.reason === "http_error" ? "http_error" : (errStatus >= 400 ? "http_error" : "network_error"));
      var nextFails = st.fails + 1, breakerTrip = nextFails === STUB_FAILS;
      stubMissRecord(st, errReason, errStatus, false, nextFails, nextFails >= STUB_FAILS);
      stubSettleResume(st);
      // A transport error between stale answers still used one fetch.
      requested.forEach(function (req, k) {
        var sec = req.ref.deref();
        if (!st.want.has(k) || !sec || sec.isConnected === false || !sec.hasAttribute("data-wb-stub") ||
            sec.getAttribute("data-th") !== req.hash) return;
        if (++stubRecovery(st, sec, k).attempts >= STUB_FAILS) {
          stubFail(st, sec, k, { reason: errReason, httpStatus: errStatus, hashMatched: false, recorded: true, quiet: breakerTrip });
        }
      });
      if (++st.fails < STUB_FAILS) {
        var wakeWant = false;
        if (st.wantDirty && st.want.size) {
          st.want.forEach(function (wk) {
            if (wakeWant || requested.has(wk)) return;
            var wsec = boardStubFind(wk);
            if (wsec && !virtualTargets.has(wk) && !st.queued.has(wk) &&
                st.unavailable.get(wk) !== wsec.getAttribute("data-th")) wakeWant = true;
          });
        }
        if (wakeWant) boardStubLoadAll();
        else { st.wantDirty = false; boardStubSchedule(STUB_RETRY_MS * st.fails); }
      } else {
        st.wantDirty = false;
        if (breakerTrip) {
          stubMissRecord(st, "circuit_breaker", errStatus, false, st.fails, true);
          stubWarnOnce("circuit_breaker", errStatus, st.fails);
        }
        boardStubs().forEach(function (s) {
          var k = topicKey(s);
          if (st.want.has(k) || stubVisible(s)) stubFlowFailure(s, k, { reason: "circuit_breaker", httpStatus: errStatus, recorded: true, quiet: true });
        });
        if (window.WsOverview && window.WsOverview.onStubFilled) window.WsOverview.onStubFilled(null);
      }
      return 0;
    });
    return st.load;
  }
  // boardStubCanon replaces a stub the canonical inputs hold with the full
  // section it stands for (same data-th).
  function boardStubCanon(k, hash, node) {
    [boardRendered, boardLatest && boardLatest.html].forEach(function (input) {
      var old = input && typeof input !== "string" && input.topics ? input.topics[k] : null;
      if (old && old.hasAttribute && old.hasAttribute("data-wb-stub") && topicSeen(old) === hash) input.topics[k] = node.cloneNode(true);
    });
  }
  // boardStubStreamOpen runs as the stream (re)opens: a transient outage that
  // stopped the fill retries from scratch.
  function boardStubStreamOpen() {
    var st = typeof BoardViewport !== "undefined" && BoardViewport ? stubSession() : stubSt(), stopped = st.fails >= STUB_FAILS;
    var missed = st.unavailable.size + (st.bgMismatch ? st.bgMismatch.size : 0);
    stubClearRecovery();
    st.unavailable.clear();
    if (st.bgMismatch) st.bgMismatch.clear();
    st.fails = 0;
    if ((stopped || missed) && boardStubs().length) boardStubSchedule(0);
  }
  // boardStubFind is the stub section standing for k, wherever the board
  // placed it (a pinned or docked topic lives outside the board region).
  function boardStubFind(k) {
    var sec = virtualFindTopic(k), all;
    if (sec && sec.hasAttribute("data-wb-stub")) return sec;
    all = boardStubs();
    for (var i = 0; i < all.length; i++) if (topicKey(all[i]) === k) return all[i];
    return null;
  }
  // boardStubDocked fills a stub outside the board region (a docked card,
  // which the virtualization leaves alone) in place, wrapped as morphBoard
  // wraps a docked topic, so the gallery keeps its node.
  function boardStubDocked(sec, node) {
    if (window.WsCards && window.WsCards.wrap) window.WsCards.wrap(node);
    while (sec.firstChild) sec.removeChild(sec.firstChild);
    while (node.firstChild) sec.appendChild(node.firstChild);
    sec.removeAttribute("data-wb-stub"); sec.removeAttribute("data-wb-virtual"); sec.removeAttribute("data-wb-residency-paused");
    if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(sec);
    vpBindSec(sec);
    virtualRefreshTopic(sec);
    stubSt().docked.push({ sec: sec, hash: topicSeen(sec) });
  }
  function stubBoard() { return typeof region === "function" ? region("board") : null; }
