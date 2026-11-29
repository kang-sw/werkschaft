  // --- viewport-first board stubs ---------------------------------------------
  // The framed page draws the board's far topics as stubs (frame_window.go):
  // the open tag and head, marked data-wb-virtual (a collapsed card) and
  // data-wb-stub (its body still on the server). One batched fetch of the
  // shared render (/s/<id>/board/topics) fills them, at idle or at once when
  // a stub is wanted (scrolled near, jumped to, searched). Each body arrives
  // as the collapsed card's stashed body, so the board's virtualization mounts
  // it as it mounts any collapsed card; a near or wanted one mounts at once. A
  // stream update to a stub replaces or stashes it as for any collapsed card
  // (morphBoard), and an unchanged one keeps its stub (data-th), so no update
  // is dropped. The canonical board inputs take the full bytes, so staging
  // compares against the topic, not its stub.
  var stubState;
  var STUB_IDLE_MS = 1200, STUB_RETRY_MS = 2000, STUB_FAILS = 4, STUB_BATCH = 512;
  function stubSt() { return stubState || (stubState = { want: new Set(), load: null, idle: false, fails: 0 }); }
  function boardStubs() {
    return doc.querySelectorAll ? Array.prototype.slice.call(doc.querySelectorAll("section.topic[data-wb-stub]")) : [];
  }
  // boardStubWant asks for sec's body now; virtualHydrate calls it for a stub.
  function boardStubWant(sec) {
    var k = sec && topicKey(sec);
    if (k === null || k === undefined) return;
    stubSt().want.add(k);
    boardStubLoadAll();
  }
  function boardStubSchedule(delay) {
    var st = stubSt();
    if (st.idle || st.load) return;
    st.idle = true;
    setTimeout(function () {
      var run = function () { st.idle = false; boardStubLoadAll(); };
      if (typeof window.requestIdleCallback === "function") window.requestIdleCallback(run, { timeout: STUB_IDLE_MS });
      else run();
    }, delay || 0);
  }
  // boardStubLoadAll fetches every stub's body in one request and resolves
  // to the count filled; a request in flight is shared. After STUB_FAILS
  // failures in a row (an older daemon without the route answers 404) it
  // stops until the stream opens again (boardStubStreamOpen).
  function boardStubLoadAll() {
    var st = stubSt();
    if (st.load) return st.load;
    if (st.fails >= STUB_FAILS) return Promise.resolve(0);
    var names = [];
    boardStubs().forEach(function (s) {
      var k = topicKey(s);
      if (k !== null && names.indexOf(k) < 0 && names.length < STUB_BATCH) names.push(k);
    });
    if (!names.length || !window.fetch) return Promise.resolve(0);
    var url = "/s/" + rid + "/board/topics?" + names.map(function (n) { return "name=" + encodeURIComponent(n); }).join("&");
    st.load = fetch(url, { credentials: "same-origin" }).then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    }).then(function (ans) {
      st.load = null; st.fails = 0;
      var n = boardStubInstall(ans && ans.topics || []);
      // Stubs past the batch go next; one the answer left (stale) waits for the stream.
      if (boardStubs().some(function (s) { return names.indexOf(topicKey(s)) < 0; })) boardStubSchedule(0);
      return n;
    }, function () {
      st.load = null;
      if (++st.fails < STUB_FAILS) boardStubSchedule(STUB_RETRY_MS * st.fails);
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
    if (typeof mountFrames === "function") mountFrames(sec);
  }
  // boardStubInstall fills each stub whose data-th the answer matches. An
  // answer from a newer render than the page holds is left alone: the stream
  // delivers that render, which replaces the stub.
  function boardStubInstall(list) {
    var st = stubSt(), n = 0, mount = [], board = typeof region === "function" ? region("board") : null;
    list.forEach(function (t) {
      var sec = t && boardStubFind(t.name);
      if (!sec || sec.getAttribute("data-th") !== t.hash) return;
      var tpl = doc.createElement("template");
      tpl.innerHTML = t.html || "";
      var node = tpl.content.firstElementChild;
      if (!node || topicKey(node) !== t.name || tpl.content.childNodes.length !== 1) return;
      boardStubCanon(t.name, t.hash, node);
      var wanted = st.want.delete(t.name);
      n++;
      if (!board || !board.contains(sec)) { boardStubDocked(sec, node); return; }
      sec.removeAttribute("data-wb-stub");
      virtualStore.set(t.name, { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: node });
      if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(t.name);
      if (wanted || (anchorSized.bounded && virtualIsNearNode(sec))) mount.push(sec);
    });
    if (!n) return 0;
    mount.forEach(function (sec) { virtualHydrate(sec, { immediate: true }); });
    virtualReconcile({ full: true });
    if (typeof syncWbUpdateItems === "function") syncWbUpdateItems();
    return n;
  }
  // boardStubWait is the pending fill a jump to id waits for, or null when no
  // stub is left to hold it.
  function boardStubWait() { return boardStubs().length ? boardStubLoadAll() : null; }
  if (window.WsBoardVirtual) {
    var stubLazySearch = window.WsBoardVirtual.hydrateLazySearch;
    // Search reads collapsed bodies (searchRoots): stubs fill first.
    window.WsBoardVirtual.hydrateLazySearch = function () {
      if (!boardStubs().length) return stubLazySearch();
      return boardStubLoadAll().then(function (n) {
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
