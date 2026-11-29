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
  // to the count filled; a request in flight is shared.
  function boardStubLoadAll() {
    var st = stubSt();
    if (st.load) return st.load;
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
      if (n && boardStubs().length) boardStubSchedule(0);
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
  function boardStubInstall(list) {
    var st = stubSt(), n = 0, mount = [];
    list.forEach(function (t) {
      var sec = t && virtualFindTopic(t.name);
      if (!sec || !sec.hasAttribute("data-wb-stub")) return;
      var tpl = doc.createElement("template");
      tpl.innerHTML = t.html || "";
      var node = tpl.content.firstElementChild;
      if (!node || topicKey(node) !== t.name || tpl.content.childNodes.length !== 1) return;
      sec.removeAttribute("data-wb-stub");
      boardStubCanon(t.name, t.hash, node);
      virtualStore.set(t.name, { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: node });
      if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(t.name);
      n++;
      if (st.want.has(t.name) || (anchorSized.bounded && virtualIsNearNode(sec))) mount.push(sec);
      st.want.delete(t.name);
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
  if (boardStubs().length) boardStubSchedule(0);
