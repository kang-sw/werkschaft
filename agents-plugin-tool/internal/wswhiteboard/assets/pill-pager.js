;(function () {
  // Open-question jump bar. Each topic's live ask stack (.wb-asks) stays in
  // normal flow, every ask expanded; a slim client-only bar (.wb-pg-bar,
  // carrying the wb-pg-ui class the board-json patcher skips) sits directly
  // before the stack as its sibling, so no server node, node key or
  // .wb-asks selector changes. The bar is position: sticky at the bottom of
  // its scroller: while the topic body above the stack is read it sticks
  // there (above the reply bar), and once the stack scrolls up into view it
  // docks as the stack's inline header. It names the open questions, shows
  // one status dot per ask and a live answered counter; a click jumps to
  // the first open ask, a dot to its own ask. The dashboard re-runs this
  // after every board swap, so a re-run refreshes the bars it already holds
  // and drops the ones whose stack left its topic.
  var d = document;
  if (!window.wsReadPhase || !window.wsWritePhase) return;
  var st = window.wbAskPager || (window.wbAskPager = {});
  if (!st.bars) st.bars = [];
  if (!st.ios) st.ios = new Map();
  if (!st.scopes) st.scopes = new Set();
  if (!st.pending) st.pending = [];
  // A crossing's target (a bar or its stack) resolves to its record in O(1).
  if (!st.byEl) st.byEl = new WeakMap();
  var UI = "wb-pg-ui";
  var ITEM_SEL = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
  var GO = '<svg class="wb-pg-go" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>';

  // Shared whiteboard assets also run on pages that ship no i18n script
  // (window.wsT), so labels fall back to English there.
  var EN = {
    "js.pill.dock.dot": "Question {0} of {1}", "js.pill.dock.jump": "Jump to open questions",
    "js.pill.dock.progress": "{0}/{1} answered", "js.pill.dock.title": "Open questions {0}"
  };
  function tr(key) {
    if (typeof window.wsT === "function") return window.wsT.apply(null, arguments);
    var a = arguments;
    return (EN[key] || key).replace(/\{(\d+)\}/g, function (m, i) { return Number(i) + 1 < a.length ? String(a[Number(i) + 1]) : m; });
  }

  function isUI(el) { return !!(el && el.classList && el.classList.contains(UI)); }
  function askKey(el) { return el.getAttribute("data-id") || el.id; }
  // Mirrors pill.js answered()/held: a pick, a ticked box, a no, a note, or
  // a reply the dashboard already sent or holds.
  function state(el) {
    var box = el.querySelector("label.ack > input, label.ck > input");
    var noted = !!(window.WsBoardNotes && window.WsBoardNotes.has("item:" + el.getAttribute("data-id")));
    if (el.querySelector('.opt[data-opt][aria-pressed="true"]') || (box && box.checked) || el.hasAttribute("data-no") || noted ||
        el.classList.contains("sent-sent") || el.classList.contains("sent-held")) return "ans";
    var pill = window.wbPill;
    if (pill && pill.isHeld && pill.isHeld(el)) return "held";
    return "open";
  }
  function setVar(el, k, v) { if (el.style.getPropertyValue(k) !== v) el.style.setProperty(k, v); }

  // The bar's scroller, found structurally (no layout read): a docked
  // gallery pane's body, a maximized topic sheet, the overview preview
  // stage's topic, the dashboard's board column where its layout makes it
  // the scroller (the live, history and worktree grids), else the document
  // (the whiteboard page, and the dashboard's board-first page, whose #bcol
  // does not scroll).
  var SCROLLERS = ".gal-pbody, section.topic[data-max], .overview-preview-stage > section.topic, .dgrid:is(.live, .history, .worktree) > #bcol";
  function scrollRoot(el) { return (el.closest && el.closest(SCROLLERS)) || null; }
  // Only a bar stuck to the board's own scroller reserves the board's
  // bottom edge; one stuck in a pane, sheet or preview does not.
  function boardRoot(root) { return !root || root.id === "bcol"; }
  // Only the board scroller carries the sticky reply bar (.r-board .reply);
  // a bar in a maximized sheet, gallery pane or preview stage sticks to its
  // own scroller's bottom edge.
  function clearOf(root, clear) { return boardRoot(root) ? clear || 0 : 0; }

  // A jump uses the form's shared ask selection (form.js wbAskJump); a page
  // without it lands on the wanted card, or on the stack itself.
  function jump(rec, want) {
    var topic = rec.asks.closest("section.topic");
    if (topic && typeof window.wbAskJump === "function") { window.wbAskJump(topic, want, "smooth"); return; }
    var target = want && want.nodeType === 1 ? want : rec.asks;
    if (window.wbHistory && window.wbHistory.navigate) window.wbHistory.navigate(target, { behavior: "smooth" });
    else target.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  function bind(asks) {
    var topic = asks.closest("section.topic");
    var bar = d.createElement("div");
    bar.className = "wb-pg-bar " + UI;
    bar.innerHTML = '<button type="button" class="wb-pg-jump">' + GO + '<span class="wb-pg-t"></span></button>' +
      '<span class="wb-pg-strip"></span><span class="wb-pg-prog"></span><span class="wb-pg-sp"></span>';
    var btn = bar.querySelector(".wb-pg-jump"), title = bar.querySelector(".wb-pg-t");
    var strip = bar.querySelector(".wb-pg-strip"), prog = bar.querySelector(".wb-pg-prog");
    var rec = {
      bar: bar, asks: asks, topic: topic, stuck: false, height: 0, stopped: false,
      owner: {}, sig: null, dots: [], root: undefined, io: null, ioKey: undefined, ioLine: undefined,
      asksIn: undefined, dirty: true
    };
    st.byEl.set(bar, rec);
    st.byEl.set(asks, rec);
    btn.setAttribute("aria-label", tr("js.pill.dock.jump"));
    btn.title = tr("js.pill.dock.jump");

    function schedule() { if (!rec.stopped) window.wsWritePhase(apply, { owner: rec.owner, key: "ask-jump" }); }
    rec.schedule = schedule;
    // The ask list and answer state, and the stack leaving (or a node landing
    // between bar and stack in) its parent; the bar's own nodes are not
    // watched. A maximize moves the bar to another scroller.
    var mo = new MutationObserver(function (ms) {
      for (var i = 0; i < ms.length; i++) {
        var m = ms[i];
        if (m.attributeName === "data-max") { rec.dirty = true; requestMeasure(); continue; }
        if (m.type === "childList" && m.target !== asks && !asks.contains(m.target)) {
          var own = true, lists = [m.addedNodes, m.removedNodes];
          for (var l = 0; l < 2 && own; l++) for (var j = 0; j < lists[l].length; j++) if (!isUI(lists[l][j])) { own = false; break; }
          if (own) continue;
        }
        schedule();
        return;
      }
    });
    mo.observe(asks, { childList: true, subtree: true, attributes: true, attributeFilter: ["class", "aria-pressed", "data-no", "data-id"] });
    if (asks.parentNode && asks.parentNode !== topic) mo.observe(asks.parentNode, { childList: true });
    if (topic) mo.observe(topic, { childList: true, attributes: true, attributeFilter: ["data-max"] });
    function onInput() { schedule(); }
    asks.addEventListener("change", onInput);
    asks.addEventListener("input", onInput);
    function onClick(e) {
      var dot = e.target && e.target.closest ? e.target.closest(".wb-pg-dot") : null;
      if (dot && bar.contains(dot)) {
        var id = dot.getAttribute("data-ask"), card = null;
        Array.prototype.some.call(asks.querySelectorAll(ITEM_SEL), function (el) { if (askKey(el) === id) { card = el; return true; } return false; });
        if (card) { jump(rec, card); return; }
      }
      jump(rec, "open");
    }
    bar.addEventListener("click", onClick);
    var offNotes = window.WsBoardNotes && window.WsBoardNotes.subscribe ? window.WsBoardNotes.subscribe(schedule) : null;

    function renderBar(items) {
      var sig = items.map(askKey).join(",");
      if (sig !== rec.sig) {
        rec.sig = sig;
        strip.textContent = "";
        rec.dots = items.map(function (el, i) {
          var dot = d.createElement("button");
          dot.type = "button";
          dot.className = "wb-pg-dot";
          dot.setAttribute("data-ask", askKey(el));
          dot.setAttribute("aria-label", tr("js.pill.dock.dot", i + 1, items.length));
          strip.appendChild(dot);
          return dot;
        });
      }
      var ans = 0;
      items.forEach(function (el, i) {
        var k = state(el);
        if (k === "ans") ans++;
        var cls = "wb-pg-dot" + (k === "open" ? "" : " wb-pg-" + k);
        if (rec.dots[i].className !== cls) rec.dots[i].className = cls;
      });
      var t = tr("js.pill.dock.title", items.length);
      if (title.textContent !== t) title.textContent = t;
      var pr = tr("js.pill.dock.progress", ans, items.length);
      if (prog.textContent !== pr) prog.textContent = pr;
    }

    function apply() {
      if (rec.stopped) return;
      var parent = asks.parentNode;
      if (!asks.isConnected || !parent || !topic || !topic.contains(asks)) { off(); return; }
      var items = Array.prototype.slice.call(asks.querySelectorAll(ITEM_SEL));
      if (!items.length) {
        // An empty stack shows no bar.
        if (bar.parentNode) { bar.parentNode.removeChild(bar); rec.dirty = true; requestMeasure(); }
        return;
      }
      if (bar.parentNode !== parent || bar.nextElementSibling !== asks) {
        parent.insertBefore(bar, asks);
        rec.dirty = true;
        requestMeasure();
      }
      // A stack moved to another scroller (a gallery pane dock or undock
      // rewraps the topic's children) may cross no line on its old observer
      // root, so the move itself re-measures and re-observes it.
      var root = scrollRoot(asks);
      if (rec.root !== undefined && root !== rec.root) { rec.dirty = true; requestMeasure(); }
      setVar(bar, "--wb-pg-bot", clearOf(root, st.replyClear) + "px");
      renderBar(items);
    }

    function off() {
      if (rec.stopped) return;
      rec.stopped = true;
      if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(rec.owner);
      mo.disconnect();
      if (rec.io) { rec.io.unobserve(bar); rec.io.unobserve(asks); }
      rec.io = null;
      if (st.byEl.get(bar) === rec) st.byEl.delete(bar);
      if (st.byEl.get(asks) === rec) st.byEl.delete(asks);
      asks.removeEventListener("change", onInput);
      asks.removeEventListener("input", onInput);
      bar.removeEventListener("click", onClick);
      if (typeof offNotes === "function") offNotes();
      if (bar.parentNode) bar.parentNode.removeChild(bar);
      rec.stuck = false;
      rec.height = 0;
      report();
    }
    rec.off = off;
    schedule();
    return rec;
  }

  // Stuck detection. One IntersectionObserver per scroller watches each
  // bar and its stack against the scroller's box shortened by the reply
  // clearance (the sticky line the bar's bottom offset sets): the stack's
  // top crossing that line (docking or undocking) and the bar reaching or
  // leaving it are the only moments its stuck state can change, so scrolling
  // does no work here. A crossing only queues a read phase (the stack's
  // crossing also records which side of the line it is on); the read phase
  // decides, and the write phase commits.
  function onCross(es) {
    var any = false;
    for (var i = 0; i < es.length; i++) {
      var rec = st.byEl.get(es[i].target);
      if (!rec || rec.stopped) continue;
      if (es[i].target === rec.asks) rec.asksIn = es[i].isIntersecting;
      rec.dirty = true;
      any = true;
    }
    if (any) requestMeasure();
  }
  function ioFor(root, clear) {
    var key = root || d, e = st.ios.get(key);
    if (e && e.clear !== clear) { e.io.disconnect(); e = null; }
    if (!e) {
      e = { clear: clear, io: new window.IntersectionObserver(onCross, { root: key, rootMargin: "0px 0px " + (-clear) + "px 0px", threshold: [0, 0.99, 1] }) };
      st.ios.set(key, e);
    }
    return e.io;
  }

  // Read phase: the reply clearance, then each bar that a crossing, a
  // change or its stuck state marked (on a clearance change, also every bar
  // on the board scroller, the only one whose sticky line moved). Stuck:
  // the bar is shown, its bottom is on the sticky line of its scroller, and
  // its own slot (the stack's top) lies below that line.
  //
  // The slot side comes from the stack's last crossing (asksIn), not from
  // comparing the two rects: at the moment the stack undocks its top can
  // sit a fraction of a pixel under the line, which a rect tolerance reads
  // as docked, and as the stack scrolls further down no new crossing fires
  // (the stack stays outside, the bar stays whole on the line), so that
  // stuck bar would stay unflagged. The stack's intersection with the
  // shortened root flips exactly when its top crosses the line, and each
  // flip queues this read, so the flag always follows the last flip; the
  // bar's own crossings (thresholds 0, 0.99, 1) cover it reaching or
  // leaving the line. Rects decide only until the first crossing arrives
  // (or with no IntersectionObserver).
  var mjob = { owner: st, key: "ask-jump-measure" };
  function measure() {
    var reply = d.querySelector(".r-board .reply"), rh = reply ? reply.offsetHeight : 0;
    var clear = rh ? rh + 16 : 0, all = clear !== st.replyClear;
    st.bars.forEach(function (r) {
      if (r.stopped || !(all || r.dirty || r.stuck)) return;
      var root = scrollRoot(r.asks);
      if (!r.dirty && !r.stuck && !boardRoot(root)) return;
      r.dirty = false;
      var key = root || d, line = clearOf(root, clear), stuck = false, h = 0;
      // Re-observe only when the bar's scroller or its sticky line moved.
      if (window.IntersectionObserver && (!r.io || r.ioKey !== key || r.ioLine !== line)) {
        if (r.io) { r.io.unobserve(r.bar); r.io.unobserve(r.asks); }
        r.io = ioFor(root, line);
        r.ioKey = key;
        r.ioLine = line;
        r.asksIn = undefined;
        r.io.observe(r.bar);
        r.io.observe(r.asks);
      }
      if (r.bar.isConnected) {
        var b = r.bar.getBoundingClientRect();
        if (b.width && b.height) {
          var a = r.asks.getBoundingClientRect(), bottom;
          if (root) {
            var rr = root.getBoundingClientRect();
            bottom = rr.top + root.clientTop + root.clientHeight;
          } else bottom = d.documentElement.clientHeight;
          h = b.height;
          var below = r.asksIn === undefined ? b.bottom < a.top - 0.5 : !r.asksIn;
          stuck = below && Math.abs(b.bottom - (bottom - line)) <= 1.5;
        }
      }
      st.pending.push({ rec: r, root: root, stuck: stuck, height: h });
    });
    st.measuredClear = clear;
    window.wsWritePhase(commit, { owner: st, key: "ask-jump-commit" });
  }
  function requestMeasure() { window.wsReadPhase(measure, mjob); }
  // Write phase: the clearance each bar sticks above, and the stuck state
  // (an attribute tests and styles key on) the capsule and reserve read.
  function commit() {
    var list = st.pending, clear = st.measuredClear || 0, moved = false;
    st.pending = [];
    if (clear !== st.replyClear) {
      st.replyClear = clear;
      // Only bars on the board scroller stick above the reply bar.
      st.bars.forEach(function (r) {
        if (r.stopped) return;
        var root = scrollRoot(r.asks);
        if (!boardRoot(root)) return;
        setVar(r.bar, "--wb-pg-bot", clearOf(root, clear) + "px");
        r.dirty = true;
      });
      requestMeasure();
    }
    list.forEach(function (x) {
      var r = x.rec;
      if (r.stopped) return;
      r.root = x.root;
      r.height = x.height;
      // A bar that changed scroller (maximize, restore) takes that
      // scroller's sticky line, then measures again against it.
      var bot = clearOf(x.root, clear) + "px";
      if (r.bar.style.getPropertyValue("--wb-pg-bot") !== bot) {
        r.bar.style.setProperty("--wb-pg-bot", bot);
        r.dirty = true;
        requestMeasure();
      }
      if (r.stuck === x.stuck) return;
      r.stuck = x.stuck;
      r.bar.toggleAttribute("data-wb-pg-stuck", x.stuck);
      moved = true;
    });
    report();
    if (moved && window.wbPill && window.wbPill.update) window.wbPill.update();
  }

  // The stuck bar's height is the board's bottom reserve: the anchor keeps
  // cards clear of it and the bottom capsule rides above it. A bar docked
  // in the flow, or one in a pane, sheet or preview, reserves nothing.
  function report() {
    var max = 0;
    st.bars = st.bars.filter(function (r) { return !r.stopped; });
    st.bars.forEach(function (r) { if (r.stuck && boardRoot(r.root) && r.height > max) max = r.height; });
    st.reserve = max;
    var vp = window.WsBoardViewport;
    if (!vp || !vp.recordViewportSizes) return;
    var gen = vp.generation ? vp.generation() : 0;
    if (max === st.reported && gen === st.reportedGen) return;
    // A dead viewport drops the write: keep it unreported so the next
    // report delivers it.
    if (vp.recordViewportSizes({ dock: max }) === false) { st.reported = undefined; return; }
    st.reported = max;
    st.reportedGen = gen;
  }
  st.dockReserve = function () { return st.reserve || 0; };

  // scan binds the stacks in, at, or around each scope (a node inserted
  // inside an unbound stack binds that stack) and refreshes the ones it
  // already holds there. Pruning walks the bar registry, never the document.
  // Only the scoped bars are marked for measuring: a bar elsewhere changes
  // its stuck state only by crossing its scroller's line, which its
  // IntersectionObserver reports.
  function scan(roots) {
    roots = Array.isArray(roots) ? roots : [roots];
    st.bars.forEach(function (r) { if (!r.asks.isConnected || !r.topic || !r.topic.contains(r.asks)) r.off(); });
    st.bars = st.bars.filter(function (r) { return !r.stopped; });
    st.ios.forEach(function (e, key) { if (key !== d && !key.isConnected) { e.io.disconnect(); st.ios.delete(key); } });
    roots.forEach(function (root) {
      var scope = root && root.querySelectorAll ? root : d;
      if (scope !== d && !scope.isConnected) return;
      var found = Array.prototype.slice.call(scope.querySelectorAll(".wb-asks"));
      var around = scope !== d && scope.closest ? scope.closest(".wb-asks") : null;
      if (around) found.unshift(around);
      found.forEach(function (asks) {
        if (!asks.closest("section.topic")) return;
        var held = st.byEl.get(asks);
        if (held && !held.stopped) { held.dirty = true; held.schedule(); return; }
        st.bars.push(bind(asks));
      });
    });
    requestMeasure();
    // A reserve a dead viewport dropped (a session swap) or one sent to an
    // earlier viewport generation goes out again, even to a board with no
    // bars left to report it.
    report();
  }
  st.scan = scan;
  function measureAll() {
    st.bars.forEach(function (r) { r.dirty = true; });
    requestMeasure();
  }
  // A bind of a node scans that node, not the board: the scopes a frame
  // collects scan together in one write phase.
  function drainScans() {
    var scopes = st.scopes;
    st.scopes = new Set();
    if (scopes.size) scan(scopes.has(d) ? [d] : Array.from(scopes));
  }
  // While frames are paused (a background tab) scopes pile up: past a small
  // cap they fold into one document scope, and a detached node is dropped.
  var SCOPE_CAP = 24;
  st.queue = function (node) {
    var scope = node && node.querySelectorAll ? node : d;
    if (scope !== d && !scope.isConnected) return;
    if (!st.scopes.has(d)) {
      if (scope === d || st.scopes.size >= SCOPE_CAP) st.scopes = new Set([d]);
      else st.scopes.add(scope);
    }
    window.wsWritePhase(drainScans, { owner: st, key: "ask-pager-scan" });
  };

  if (!st.onResize) {
    st.onResize = function () { if (st.measure) st.measure(); };
    window.addEventListener("resize", st.onResize);
  }
  st.measure = measureAll;
  ;(function (bindBoard) {
    if (!bindBoard || bindBoard.wbAskPagerBound) return;
    window.wbBindBoard = function (node) {
      bindBoard(node);
      var pager = window.wbAskPager;
      if (pager && pager.queue) pager.queue(node);
    };
    window.wbBindBoard.wbAskPagerBound = true;
  })(window.wbBindBoard);
  st.queue(d);
})();
