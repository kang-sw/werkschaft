  // --- viewport-first board stubs ---------------------------------------------
  // Far topics start as stubs (data-wb-virtual + data-wb-stub) and fill via
  // /s/<id>/board/topics in priority order (wanted, visible, mounted, outward).
  var stubState;
  var STUB_IDLE_MS = 1200, STUB_RETRY_MS = 2000, STUB_FAILS = 4, STUB_BATCH = 64, STUB_SLICE_MS = 6;
  function stubSt() { return stubState || (stubState = { want: new Set(), load: null, idle: false, fails: 0, queue: [], queued: new Map(), drain: 0, filled: 0 }); }
  function boardStubs() {
    return doc.querySelectorAll ? Array.prototype.slice.call(doc.querySelectorAll("section.topic[data-wb-stub]")) : [];
  }
  function stubNow() { return typeof performance !== "undefined" && performance.now ? performance.now() : Date.now(); }
  // boardStubWant asks for sec's body now; virtualHydrate calls it for a stub.
  // A body already waiting in the paced queue installs on the next microtask,
  // outside the virtualization pass that asked.
  function boardStubWant(sec) {
    var k = sec && topicKey(sec), st = stubSt();
    if (k === null || k === undefined) return;
    st.want.add(k);
    if (st.queued.has(k)) Promise.resolve().then(function () { stubFlush(k); });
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
  // boardStubLoadAll fetches every stub's body in one request and resolves
  // to the count filled; a request in flight is shared. After STUB_FAILS
  // failures in a row (an older daemon without the route answers 404) it
  // stops until the stream opens again (boardStubStreamOpen). A stub whose
  // body already waits in the paced queue is not fetched again.
  function boardStubLoadAll() {
    var st = stubSt();
    if (st.load) return st.load;
    if (st.fails >= STUB_FAILS) {
      if (window.WsOverview && window.WsOverview.onStubFilled) window.WsOverview.onStubFilled(null);
      return Promise.resolve(0);
    }
    var names = [];
    boardStubs().forEach(function (s) {
      var k = topicKey(s);
      if (k !== null && !st.queued.has(k) && names.indexOf(k) < 0) names.push(k);
    });
    names = stubOrder(names).slice(0, STUB_BATCH);
    if (!names.length || !window.fetch) return Promise.resolve(0);
    var vpGen = BoardViewport.generation();
    var url = "/s/" + rid + "/board/topics?" + names.map(function (n) { return "name=" + encodeURIComponent(n); }).join("&");
    st.load = fetch(url, { credentials: "same-origin" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0; // a swap or reset superseded this answer
      st.load = null; st.fails = 0;
      var n = boardStubInstall(ans && ans.topics || []);
      // Stubs past the batch go next; one the answer left (stale) waits for the stream.
      if (boardStubs().some(function (s) { var k = topicKey(s); return names.indexOf(k) < 0 && !st.queued.has(k); })) boardStubSchedule(0);
      return n;
    }, function () {
      if (stubState !== st || BoardViewport.generation() !== vpGen) return 0;
      st.load = null;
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
    st.fails = 0;
    if (stopped && boardStubs().length) boardStubSchedule(0);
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
    sec.removeAttribute("data-wb-stub"); sec.removeAttribute("data-wb-virtual");
    if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(sec);
    if (typeof mountFrames === "function") mountFrames(sec);
  }
  function stubBoard() { return typeof region === "function" ? region("board") : null; }
  // stubFill fills the stub t names when its live data-th still matches,
  // checked at install time: a stream update that replaced, stashed or
  // removed the topic while its body queued wins. Returns false, true, or the
  // section to mount (wanted, or near a bounded board).
  function stubFill(t, board) {
    var st = stubSt(), sec = t && boardStubFind(t.name);
    if (!sec || sec.getAttribute("data-th") !== t.hash) return false;
    var tpl = doc.createElement("template");
    tpl.innerHTML = t.html || "";
    var node = tpl.content.firstElementChild;
    if (!node || topicKey(node) !== t.name || tpl.content.childNodes.length !== 1) return false;
    boardStubCanon(t.name, t.hash, node);
    var wanted = st.want.delete(t.name);
    st.filled++;
    if (!board || !board.contains(sec)) {
      if (!sec.hasAttribute("data-overview-live")) { boardStubDocked(sec, node); return true; }
      sec.removeAttribute("data-wb-stub");
      virtualStore.set(t.name, { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: node });
      vpInvVirtual(t.name);
      return sec;
    }
    sec.removeAttribute("data-wb-stub");
    virtualStore.set(t.name, { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: node });
    if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(t.name);
    return wanted || (anchorSized.bounded && virtualIsNearNode(sec)) ? sec : true;
  }
  // stubFillList fills list now and reconciles once when anything filled.
  function stubFillList(list) {
    var n = 0, mount = [], board = stubBoard();
    list.forEach(function (t) { var r = stubFill(t, board); if (r) { n++; if (r !== true) mount.push(r); } });
    if (n) stubSettle(mount);
    return n;
  }
  // One batch: every fill and hydrate lands in one anchored frame, before paint.
  function stubSettle(mount) {
    var update = BoardScroll.beginUpdate("stub-settle");
    try {
      mount.forEach(function (sec) {
        virtualHydrate(sec);
        if (sec && sec.hasAttribute && sec.hasAttribute("data-overview-live") && window.WsOverview && window.WsOverview.onStubFilled) window.WsOverview.onStubFilled(sec);
      });
      virtualReconcile({ full: true });
    } finally { BoardScroll.commitUpdate(update); }
    if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
    stubSt().filled = 0;
  }
  function stubDequeue(t) { var st = stubSt(); st.queued.delete(t.name); return t; }
  // boardStubInstall fills each stub whose data-th the answer matches: wanted,
  // near and docked ones at once, the rest queued for stubDrain. An answer
  // from a newer render than the page holds is left alone: the stream
  // delivers that render, which replaces the stub. Without frames (no
  // requestAnimationFrame) everything fills at once.
  function boardStubInstall(list) {
    var st = stubSt(), now = [], board = stubBoard(), paced = typeof window.requestAnimationFrame === "function";
    list.forEach(function (t) {
      var sec = t && boardStubFind(t.name);
      if (!sec || sec.getAttribute("data-th") !== t.hash) return;
      if (!paced || st.want.has(t.name) || !board || !board.contains(sec) || virtualIsNearNode(sec)) now.push(t);
      else if (!st.queued.has(t.name)) { st.queued.set(t.name, t); st.queue.push(t); }
      else Object.assign(st.queued.get(t.name), t);
    });
    now.sort(function (a, b) { return Number(st.want.has(b.name)) - Number(st.want.has(a.name)); });
    var t0 = stubNow(), n = 0, mount = [];
    now.forEach(function (t, i) {
      if (paced && i > 0 && stubNow() - t0 >= STUB_SLICE_MS) {
        if (!st.queued.has(t.name)) { st.queued.set(t.name, t); st.queue.push(t); }
        else Object.assign(st.queued.get(t.name), t);
        return;
      }
      var r = stubFill(t, board);
      if (r) { n++; if (r !== true) mount.push(r); }
    });
    if (n) stubSettle(mount);
    stubDrainSchedule();
    return n;
  }
  function stubDrainSchedule() {
    var st = stubSt();
    if (st.drain || !st.queue.length) return;
    st.drain = window.requestAnimationFrame(function () { st.drain = 0; stubDrain(); });
  }
  // stubDrain fills queued bodies for STUB_SLICE_MS (one at least), then
  // yields to the next frame. It reconciles only when a slice filled a card
  // to mount (the anchor moved near it) and once when the queue empties.
  function stubDrain() {
    var st = stubSt(), t0 = stubNow(), mount = [], board = stubBoard(), any = false;
    while (st.queue.length && (!any || stubNow() - t0 < STUB_SLICE_MS)) {
      var t = stubDequeue(st.queue.shift()), r = stubFill(t, board);
      any = true;
      if (r && r !== true) mount.push(r);
    }
    if (mount.length || (!st.queue.length && st.filled)) stubSettle(mount);
    stubDrainSchedule();
  }
  // stubFlush fills the queued body for k now, or with no k every queued
  // body (a jump or a search needs them all), and returns the count filled.
  function stubFlush(k) {
    var st = stubSt(), list;
    if (k !== undefined) {
      if (!st.queued.has(k)) return 0;
      list = [stubDequeue(st.queued.get(k))];
      st.queue = st.queue.filter(function (t) { return t.name !== k; });
    } else {
      list = st.queue.splice(0).map(stubDequeue);
    }
    return stubFillList(list);
  }
  // boardStubWait is the pending fill a jump to id waits for, the paced queue
  // flushed on arrival, or null when no stub is left to hold it.
  function boardStubWait() {
    if (!boardStubs().length) return null;
    return boardStubLoadAll().then(function (n) { return (n || 0) + stubFlush(); });
  }
  if (window.WsBoardVirtual) {
    var stubLazySearch = window.WsBoardVirtual.hydrateLazySearch;
    // Search reads collapsed bodies (searchRoots): stubs fill first.
    window.WsBoardVirtual.hydrateLazySearch = function () {
      if (!boardStubs().length) return stubLazySearch();
      return boardStubWait().then(function (n) {
        return stubLazySearch().then(function (m) { return (n || 0) + (m || 0); });
      });
    };
    window.WsBoardVirtual.loadStubs = boardStubLoadAll;
  }
  // connected(true) (dashboard-stream.js) is the stream's (re)open; the
  // fragments share one scope, so chaining it here keeps the stream file as is.
  if (typeof connected === "function") {
    var stubConnected = connected;
    connected = function (on) { stubConnected(on); if (on) boardStubStreamOpen(); };
  }
  if (boardStubs().length) boardStubSchedule(0);
