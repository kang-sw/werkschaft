  // --- viewport-first board stubs ---------------------------------------------
  // Far topics start as stubs (data-wb-virtual + data-wb-stub) and fill via
  // /s/<id>/board/topics in priority order (wanted, visible, mounted, outward).
  var stubState;
  var STUB_IDLE_MS = 1200, STUB_RETRY_MS = 2000, STUB_FAILS = 4, STUB_BATCH = 12, STUB_SLICE_MS = 6;
  function stubSt() {
    return stubState || (stubState = { gen: null, fillSlice: 0, settleSlice: 0, dockSlice: 0, flushSlice: 0, loading: 0, want: new Set(), wantImmediate: new Set(), manual: new Set(), unavailable: new Map(), load: null, wait: null, waitAttempt: null, idle: false, fails: 0, queue: [], queued: new Map(), drain: 0, filled: 0, mount: [], docked: [], settle: false, reconcile: false, flow: false, tail: null, update: null, dockQueued: false, searches: 0, chips: false, sliceEnd: 0 });
  }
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
      if (st.loading) stubLoadingApply(false);
      stubState = undefined;
      st = stubSt();
    }
    st.gen = gen;
    return st;
  }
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
  // boardStubWant asks for sec's body now; virtualHydrate calls it for a stub.
  // A body already waiting in the paced queue installs on the next microtask,
  // outside the virtualization pass that asked.
  function boardStubWant(sec, opts) {
    var k = sec && topicKey(sec), st = stubSession();
    if (k === null || k === undefined) return;
    if (!st.queued.has(k) && st.unavailable.get(k) === sec.getAttribute("data-th")) return;
    var manual = !!(opts && opts.manual);
    if (manual && st.manual) st.manual.add(k);
    if (opts && opts.immediate && st.wantImmediate) st.wantImmediate.add(k);
    st.want.add(k);
    if (st.queued.has(k)) {
      var gen = BoardViewport.generation();
      Promise.resolve().then(function () { if (stubCurrent(st, gen)) stubFlush(k); });
    }
    else boardStubLoadAll();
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
    if (st.idle || st.load) return;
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
    var requested = new Map(names.map(function (k) { var sec = boardStubFind(k); return [k, sec && sec.getAttribute("data-th")]; }));
    var vpGen = BoardViewport.generation();
    var url = "/s/" + rid + "/board/topics?" + names.map(function (n) { return "name=" + encodeURIComponent(n); }).join("&");
    st.load = fetch(url, { credentials: "same-origin" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0; // a swap or reset superseded this answer
      st.load = null; st.fails = 0;
      // A successful response may omit a topic, carry a stale hash or invalid
      // HTML. Retry that revision only after a stream reconnect/change.
      requested.forEach(function (hash, k) { st.unavailable.set(k, hash); });
      var n = boardStubInstall(ans && ans.topics || []);
      // A wholly missing or stale batch has no install to resume the flow.
      if ((flow || st.flow) && !st.queue.length && !st.settle) stubSettleSchedule([]);
      stubSettleResume(st);
      // Stubs past the batch go next; one the answer left (stale) waits for the stream.
      if (boardStubs().some(function (s) { var k = topicKey(s); return st.unavailable.get(k) !== s.getAttribute("data-th") && (!virtualEvictedMeta.has(k) || st.want.has(k)) && names.indexOf(k) < 0 && !st.queued.has(k); })) boardStubSchedule(0);
      return n;
    }, function () {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0;
      st.load = null;
      stubSettleResume(st);
      if (++st.fails < STUB_FAILS) boardStubSchedule(STUB_RETRY_MS * st.fails);
      else if (window.WsOverview && window.WsOverview.onStubFilled) window.WsOverview.onStubFilled(null);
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
    if (!node || topicKey(node) !== t.name || tpl.content.childNodes.length !== 1) return false;
    boardStubCanon(t.name, t.hash, node);
    st.unavailable.delete(t.name);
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
    var update = BoardScroll.beginUpdate("stub-settle");
    var hydrated = [], immSet = new Set();
    try {
      mount.forEach(function (sec) { stubHydrateMount(st, sec, hydrated, immSet); });
      if (full !== false) virtualReconcile({ full: true });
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
    if (!st.queue.length && !st.mount.length && !st.update && !st.reconcile) return Promise.resolve(0);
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
          stubEnd(stubSpan("boardStubFlush"), { count: 0, remaining: st.queue.length + st.mount.length, generation: gen, cancelled: true, deferred: true, slice: st.flushSlice++, reason: "search-jump" });
          handOff();
          done(0);
          return;
        }
        var tok = stubSpan("boardStubFlush"), start = stubNow(), count = 0;
        var pending = st.update;
        st.update = null;
        var update = BoardScroll.beginUpdate("stub-flush");
        var hydrated = [], immSet = new Set();
        try {
          // A cancellation midway leaves the loops, not the function: the
          // check after the commit still settles the promise.
          while (st.queue.length && stubAttemptAlive(st, gen, attempt) && (count === 0 || stubNow() - start < STUB_SLICE_MS)) {
            var t = stubDequeue(st.queue.shift()), r = stubFill(t, board);
            if (r) {
              filled++; count++;
              if (r !== true && st.mount.indexOf(r) < 0) st.mount.push(r);
            }
          }
          while (st.mount.length && stubAttemptAlive(st, gen, attempt) && (count === 0 || stubNow() - start < STUB_SLICE_MS)) {
            stubHydrateMount(st, st.mount.shift(), hydrated, immSet);
            count++;
          }
          if (stubAttemptAlive(st, gen, attempt) && !st.queue.length && !st.mount.length) stubSettleTail(st, gen, start, count);
        } finally {
          if (pending) BoardScroll.commitUpdate(pending);
          BoardScroll.commitUpdate(update);
          stubEnd(tok, { count: count, remaining: st.queue.length + st.mount.length, generation: gen, cancelled: !stubAttemptAlive(st, gen, attempt), deferred: true, slice: st.flushSlice++, reason: "search-jump" });
        }
        if (!stubAttemptAlive(st, gen, attempt)) { handOff(); done(0); return; }
        if (hydrated.length && typeof virtualHydratePost === "function") {
          virtualHydratePost(hydrated, { deferred: true, immediateSet: immSet });
        }
        if (st.queue.length || st.mount.length || st.tail || st.reconcile) {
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
    if (!window.fetch || attempt.cancelled) return Promise.resolve(null);
    return fetch("/s/" + rid + "/board/topics?name=" + encodeURIComponent(name), {
      credentials: "same-origin", signal: attempt.controller ? attempt.controller.signal : undefined
    }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      return (ans && ans.topics || []).filter(function (t) { return t && t.name === name; })[0] || null;
    }).catch(function () { return null; });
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
  if (boardStubs().length) boardStubSchedule(0);
