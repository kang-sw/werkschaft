  // --- viewport-first board stubs ---------------------------------------------
  // Far topics start as stubs (data-wb-virtual + data-wb-stub) and fill via
  // /s/<id>/board/topics in priority order (wanted, visible, mounted, outward).
  var stubState;
  var STUB_IDLE_MS = 1200, STUB_RETRY_MS = 2000, STUB_FAILS = 4, STUB_BATCH = 12, STUB_SLICE_MS = 6;
  function stubSt() {
    return stubState || (stubState = { gen: null, fillSlice: 0, settleSlice: 0, dockSlice: 0, flushSlice: 0, loading: 0, want: new Set(), wantImmediate: new Set(), manual: new Set(), unavailable: new Map(), recovery: new Map(), load: null, wait: null, waitAttempt: null, idle: false, fails: 0, queue: [], queued: new Map(), drain: 0, filled: 0, mount: [], docked: [], settle: false, reconcile: false, flow: false, tail: null, update: null, dockQueued: false, searches: 0, chips: false, sliceEnd: 0 });
  }
  function stubClearRecovery() {
    if (stubState) stubState.recovery.forEach(function (_, k) { stubForget(k); });
  }
  if (typeof onSessionReset === "function") onSessionReset(stubClearRecovery);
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
      if (st.loading) stubLoadingApply(false);
      stubState = undefined;
      st = stubSt();
    }
    st.gen = gen;
    return st;
  }
  // Dump probes must never start a session or disclose keys or revisions.
  window.WsBoardStubAvailability = function (topics) {
    var st = stubState, count = 0;
    var flags = Array.prototype.map.call(topics, function (s) {
      var missing = !!(st && st.gen === BoardViewport.generation() && s.hasAttribute("data-wb-stub") &&
        st.unavailable.get(topicKey(s)) === s.getAttribute("data-th"));
      if (missing) count++;
      return missing;
    });
    return { unavailable: count, flags: flags };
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
      if (st.mount.length || (stubTailDue(st) && !st.queue.length && !st.load)) { stubSettleSchedule([], false); return; }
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
    if (st.queue.length || st.mount.length || stubTailDue(st)) stubSettleSchedule([], false);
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
    if (!st.mount.length && !stubTailDue(st) && !st.update) return;
    var tok = stubSpan("boardStubSettle"), start = stubNow(), count = 0;
    var pending = st.update;
    st.update = null;
    // The viewport expires synchronous batches at a frame/user-input boundary.
    // Keep its pre-write anchor, but give hydration a fresh synchronous batch.
    var update = BoardScroll.beginUpdate("stub-settle");
    var hydrated = [], immSet = new Set();
    try {
      while (st.mount.length && (count === 0 || stubNow() - start < STUB_SLICE_MS)) {
        if (!stubCurrent(st, gen)) return;
        stubHydrateMount(st, st.mount.shift(), hydrated, immSet);
        count++;
      }
      if (!stubCurrent(st, gen)) return;
      if (!st.mount.length && !st.queue.length && !st.load) stubSettleTail(st, gen, start, count);
    } finally {
      if (pending) BoardScroll.commitUpdate(pending);
      BoardScroll.commitUpdate(update);
      stubEnd(tok, { count: count, remaining: st.mount.length + st.queue.length, generation: gen, cancelled: !stubCurrent(st, gen), deferred: true, slice: st.settleSlice++, reason: "anchor-reconcile" });
    }
    if (hydrated.length && stubCurrent(st, gen) && typeof virtualHydratePost === "function") {
      virtualHydratePost(hydrated, { deferred: true, immediateSet: immSet });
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
  function stubFail(st, sec, k) {
    var r = stubRecovery(st, sec, k);
    if (r.timer) { clearTimeout(r.timer); r.timer = 0; }
    st.unavailable.set(k, r.hash);
    // Reopening Quick Look sets aria-busy again even for a stopped stub.
    if (sec.hasAttribute("data-overview-live") && window.WsOverview && window.WsOverview.onStubFilled)
      window.WsOverview.onStubFilled(null);
    if (sec.hasAttribute("data-wb-stub-failed")) return;
    sec.setAttribute("data-wb-stub-failed", "1");
    boardResidencyPaused(sec, false);
  }
  function stubFlowFailure(sec, k) {
    var st = stubState;
    if (st && st.fails >= STUB_FAILS && !virtualTargets.has(k) && !st.queued.has(k) &&
        !sec.hasAttribute("data-wb-stub-failed") && !st.recovery.get(k)?.loading && !virtualExcluded(sec))
      stubFail(st, sec, k);
  }
  function stubAfterHold(sec) {
    if (!sec || !sec.hasAttribute("data-wb-stub")) return;
    var k = topicKey(sec), meta = virtualEvictedMeta.get(k);
    // A cancelled jump may never have fetched this offscreen topic.
    if (meta && meta.oversized === sec.getAttribute("data-th")) stubFail(stubSession(), sec, k);
    else if (stubVisible(sec)) boardStubWant(sec);
  }
  // An omitted or stale answer is transient only for a wanted stub.
  // Keep it unavailable to unrelated batches throughout the backoff.
  function stubMiss(st, sec, k) {
    var r = stubRecovery(st, sec, k);
    st.unavailable.set(k, r.hash);
    if (!st.want.has(k) || virtualTargets.has(k)) return;
    if (++r.attempts >= STUB_FAILS) { stubFail(st, sec, k); return; }
    function retry() {
      if (!stubCurrent(st, st.gen) || st.recovery.get(k) !== r) return;
      var live = boardStubFind(k);
      if (!live || !stubRevision(st, live, k)) { stubForget(k); return; }
      if (virtualTargets.has(k) || !st.want.has(k) || !stubVisible(live) || st.fails >= STUB_FAILS) {
        stubFail(st, live, k); return;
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
    var r = stubRecovery(st, sec, k);
    r.loading = true;
    boardTopicFetch(k, {}).then(function (t) {
      if (!stubCurrent(st, st.gen) || st.recovery.get(k) !== r) return;
      r.loading = false;
      if (boardStubFind(k) !== sec || sec.getAttribute("data-th") !== r.hash) { stubForget(k); return; }
      if (!t || t.hash !== r.hash) stubFail(st, sec, k);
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
      if (!r || !r.timer) stubFail(st, sec, k);
      return;
    }
    if (manual && st.manual) st.manual.add(k);
    if (opts && opts.immediate && st.wantImmediate) st.wantImmediate.add(k);
    st.want.add(k);
    if (st.queued.has(k)) {
      var gen = BoardViewport.generation();
      Promise.resolve().then(function () { if (stubCurrent(st, gen)) stubFlush(k); });
    }
    else if (st.fails >= STUB_FAILS) {
      if (manual) stubLoadStopped(st, sec, k);
      else stubFail(st, sec, k);
    } else boardStubLoadAll();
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
    var st = stubSt();
    if (st.idle || st.load || st.fails >= STUB_FAILS) return;
    st.idle = true;
    setTimeout(function () {
      var run = function () { st.idle = false; if (stubState === st) boardStubLoadAll(); };
      if (typeof window.requestIdleCallback === "function") window.requestIdleCallback(run, { timeout: STUB_IDLE_MS });
      else run();
    }, delay || 0);
  }
  // A resumable reconcile still has prune and update steps to run.
  // Starting a fetch inside it would stall that tail until the response.
  function boardStubFlow() {
    var st = stubSession();
    if (st.tail || st.load || st.queue.length || st.mount.length || st.settle) st.flow = true;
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
    var candidates = new Set(), overflow = [];
    var flow = !includeEvicted && virtualEvictedMeta.size && !BoardViewport.bounded() &&
      !(typeof boardRevealHidden === "function" && boardRevealHidden());
    var settling = flow && (st.queue.length || st.mount.length || st.settle || st.tail);
    var paused = window.wsResidencyLedger && !window.wsResidencyLedger.canAutoExpand("board");
    boardStubs().forEach(function (s) {
      var k = topicKey(s);
      if (virtualTargets.has(k)) return;
      var r = stubRevision(st, s, k);
      if (r && r.retryDue && !st.unavailable.has(k) && !stubVisible(s)) { stubFail(st, s, k); return; }
      var automatic = !includeEvicted && !st.want.has(k) && !st.manual.has(k);
      if (automatic && paused) {
        if (!s.hasAttribute("data-wb-residency-paused")) boardResidencyPaused(s, true);
        return;
      }
      if (k === null || st.unavailable.get(k) === s.getAttribute("data-th") || (tried && tried.has(k)) || st.queued.has(k)) return;
      // Defer background work as a unit, including ordinary page stubs
      // sharing the batch. Navigation and manual requests can go first.
      if (automatic && settling) { st.flow = true; return; }
      var meta = virtualEvictedMeta.get(k);
      if (automatic && meta) {
        if (flow && overflow.length < STUB_BATCH && meta.excluded && !virtualExcluded(s) &&
            meta.oversized !== s.getAttribute("data-th")) overflow.push(k);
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
    var vpGen = BoardViewport.generation();
    var url = "/s/" + rid + "/board/topics?" + names.map(function (n) { return "name=" + encodeURIComponent(n); }).join("&");
    st.load = fetch(url, { credentials: "same-origin" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0; // a swap or reset superseded this answer
      st.load = null; st.fails = 0;
      var list = (ans && Array.isArray(ans.topics) ? ans.topics : []).filter(function (t) {
        var req = t && requested.get(t.name);
        var sec = req && req.ref.deref();
        if (!sec || req.matched || req.hash !== t.hash || sec.isConnected === false || sec.getAttribute("data-th") !== req.hash ||
            !sec.hasAttribute("data-wb-stub")) return false;
        req.matched = true;
        return true;
      });
      requested.forEach(function (req, k) {
        if (req.matched) return;
        var sec = boardStubFind(k);
        if (sec && sec === req.ref.deref() && sec.getAttribute("data-th") === req.hash) stubMiss(st, sec, k);
      });
      var n = boardStubInstall(list);
      // A wholly missing or stale batch has no install to resume the flow.
      if ((flow || st.flow) && !st.queue.length && !st.settle) stubSettleSchedule([]);
      stubSettleResume(st);
      // Continue past this batch without racing a held jump or a backoff.
      if (boardStubs().some(function (s) {
        var k = topicKey(s), req = requested.get(k), hash = s.getAttribute("data-th");
        return (!req || req.hash !== hash || req.ref.deref() !== s) && !virtualTargets.has(k) && st.unavailable.get(k) !== hash &&
          (!virtualEvictedMeta.has(k) || st.want.has(k)) && !st.queued.has(k);
      })) boardStubSchedule(0);
      return n;
    }, function () {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0;
      st.load = null;
      stubSettleResume(st);
      // A transport error between stale answers still used one fetch.
      requested.forEach(function (req, k) {
        var sec = req.ref.deref();
        if (!st.want.has(k) || !sec || sec.isConnected === false || !sec.hasAttribute("data-wb-stub") ||
            sec.getAttribute("data-th") !== req.hash) return;
        if (++stubRecovery(st, sec, k).attempts >= STUB_FAILS) stubFail(st, sec, k);
      });
      if (++st.fails < STUB_FAILS) boardStubSchedule(STUB_RETRY_MS * st.fails);
      else {
        boardStubs().forEach(function (s) {
          var k = topicKey(s);
          if (st.want.has(k) || stubVisible(s)) stubFlowFailure(s, k);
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
    var st = stubSt(), stopped = st.fails >= STUB_FAILS;
    var missed = st.unavailable.size;
    stubClearRecovery();
    st.unavailable.clear(); st.fails = 0;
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
