;(function () {
  // The topic owns a client-only footer. Nonempty stacks keep their question
  // dots and progress. Otherwise the footer jumps to the server's latest
  // message. Both modes stick above the reply bar until their flow slot
  // reaches the bottom of the scroller.
  var d = document;
  if (!window.wsReadPhase || !window.wsWritePhase) return;
  var st = window.wbAskPager || (window.wbAskPager = {});
  if (!st.bars) st.bars = [];
  if (!st.ios) st.ios = new Map();
  if (!st.scopes) st.scopes = new Set();
  if (!st.pending) st.pending = [];
  if (!st.topics) st.topics = new WeakMap();
  // A crossing's target (a bar or its flow anchor) resolves in O(1).
  if (!st.byEl) st.byEl = new WeakMap();
  var UI = "wb-pg-ui";
  var ITEM_SEL = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
  var GO = '<svg class="wb-pg-go" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>';

  // Shared whiteboard assets also run on pages that ship no i18n script
  // (window.wsT), so labels fall back to English there.
  var EN = {
    "js.pill.dock.dot": "Question {0} of {1}", "js.pill.dock.jump": "Jump to open questions",
    "js.pill.dock.latest": "View latest message", "js.pill.dock.latest_jump": "Jump to latest message",
    "js.pill.dock.progress": "{0}/{1} answered", "js.pill.dock.title": "Open questions {0}"
  };
  function tr(key) {
    if (typeof window.wsT === "function") return window.wsT.apply(null, arguments);
    var a = arguments;
    return (EN[key] || key).replace(/\{(\d+)\}/g, function (m, i) { return Number(i) + 1 < a.length ? String(a[Number(i) + 1]) : m; });
  }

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

  function latestEntry(topic) {
    if (topic.classList.contains("closed") || topic.hasAttribute("data-wb-virtual")) return null;
    if (topic.getAttribute("data-size") === "fold" && !topic.hasAttribute("data-max") && !topic.hasAttribute("data-overview-live")) return null;
    return topic.getAttribute("data-latest-message-entry");
  }

  // A held gate or history promise must not retain a retired topic.
  function jumpLatest(ref, preview) {
    var dashboard = !preview && window.wbBoardJump;
    var gate = !preview && !dashboard && window.wbPill && window.wbPill.beforeNavigate;
    var attempt = st.jump = { ref: ref, preview: preview }, entry, topicID;
    function currentTopic(resolving) {
      var rec = ref.deref();
      if (st.jump !== attempt || !rec || rec.stopped || !rec.bar.isConnected) return null;
      var topic = rec.topic;
      if (!topic.isConnected || preview !== topic.hasAttribute("data-overview-live")) return null;
      if (topicID !== undefined && topicID !== topic.getAttribute("data-topic")) return null;
      return resolving || !entry || entry === latestEntry(topic) ? topic : null;
    }
    function cancel() { if (st.jump === attempt) st.jump = null; }
    function resolveEntry() {
      var topic = currentTopic(true), latest = topic && latestEntry(topic);
      if (typeof latest === "string" && /^e[1-9][0-9]*$/.test(latest)) entry = latest;
      return entry;
    }
    function diagnose() {
      var topic = currentTopic(!!dashboard);
      if (!topic) return;
      cancel();
      try { console.warn("Latest message unavailable", topic.getAttribute("data-topic"), entry); } catch (_) {}
    }
    function admitted() {
      var topic = currentTopic();
      if (entry || !topic) return;
      entry = latestEntry(topic);
      if (!entry) return;
      topicID = topic.getAttribute("data-topic");
      // The dashboard owns admission, hydration and landing. Overview holds
      // that gate until it exits, so its live topic navigates locally.
      if (dashboard) return window.wbBoardJump(entry, { onMiss: diagnose, resolveEntry: resolveEntry });
      var history = window.wbHistory, unfold = window.WsCards && window.WsCards.unfoldTopic;
      var opts = gate ? { keep: true } : undefined;
      if (!history || !history.loadTarget) return diagnose();
      var landed = preview ? history.loadTarget(topic, entry, unfold) : history.loadTarget(topic, entry, unfold, false, opts);
      if (landed) return;
      // loading() claims the landing, including when two clicks share a fetch.
      var pending = history.loading && history.loading(entry);
      if (!pending) return diagnose();
      pending.then(function (ok) {
        var live = currentTopic();
        if (live && (!ok || !history.loadTarget(live, entry, unfold, true, opts))) diagnose();
      }).catch(diagnose);
    }
    if (!gate || gate(admitted, { cancel: cancel })) admitted();
  }

  function makeBar(topic, asks, schedule) {
    var bar = d.createElement("div");
    bar.className = "wb-pg-bar " + UI;
    bar.innerHTML = asks ?
      '<button type="button" class="wb-pg-jump">' + GO + '<span class="wb-pg-t"></span></button>' +
      '<span class="wb-pg-strip"></span><span class="wb-pg-prog"></span><span class="wb-pg-sp"></span>' :
      '<button type="button" class="wb-pg-jump"><span class="wb-pg-t"></span><span aria-hidden="true">↓</span></button>';
    var btn = bar.querySelector(".wb-pg-jump"), title = bar.querySelector(".wb-pg-t");
    var strip = bar.querySelector(".wb-pg-strip"), prog = bar.querySelector(".wb-pg-prog");
    var rec = {
      bar: bar, asks: asks, topic: topic, anchor: null, sentinel: null, stuck: false, height: 0, stopped: false,
      sig: null, dots: [], root: undefined, io: null, anchorIn: undefined, dirty: true
    };
    btn.title = asks ? tr("js.pill.dock.jump") : tr("js.pill.dock.latest_jump");
    btn.setAttribute("aria-label", btn.title);
    if (!asks) title.textContent = tr("js.pill.dock.latest");

    function onClick(e) {
      if (!asks) return jumpLatest(new WeakRef(rec), topic.hasAttribute("data-overview-live"));
      st.jump = null;
      var dot = e.target && e.target.closest ? e.target.closest(".wb-pg-dot") : null;
      if (dot && bar.contains(dot)) {
        var id = dot.getAttribute("data-ask"), card = null;
        Array.prototype.some.call(asks.querySelectorAll(ITEM_SEL), function (el) { if (askKey(el) === id) { card = el; return true; } return false; });
        if (card) { jump(rec, card); return; }
      }
      jump(rec, "open");
    }
    bar.addEventListener("click", onClick);
    var offNotes = null;
    if (asks) {
      asks.addEventListener("change", schedule);
      asks.addEventListener("input", schedule);
      if (window.WsBoardNotes && window.WsBoardNotes.subscribe) offNotes = window.WsBoardNotes.subscribe(schedule);
    }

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

    rec.renderBar = renderBar;
    rec.off = function () {
      if (rec.stopped) return;
      rec.stopped = true;
      unwatch(rec);
      if (asks) {
        asks.removeEventListener("change", schedule);
        asks.removeEventListener("input", schedule);
      }
      if (typeof offNotes === "function") offNotes();
      bar.removeEventListener("click", onClick);
      if (bar.parentNode) bar.parentNode.removeChild(bar);
      if (rec.sentinel && rec.sentinel.parentNode) rec.sentinel.parentNode.removeChild(rec.sentinel);
      if (rec.stuck) st.liftChanged = true;
      // Removing a whole board retires many bars in one scheduler pass.
      var last = st.bars.pop();
      if (last !== rec) {
        st.bars[rec.index] = last;
        last.index = rec.index;
      }
      if (!st.bars.length) {
        st.moves.disconnect();
        st.moves = null;
      }
      requestMeasure();
    };
    trackMount(topic);
    rec.index = st.bars.length;
    st.bars.push(rec);
    return rec;
  }

  // A topic can outlive its stack, its gallery wrapper and even its entire
  // virtualized body. Keep the observer with the topic, but allocate a bar,
  // listeners and intersection targets only while there is a footer to show.
  function child(parent, cls) {
    for (var i = 0; i < parent.children.length; i++) {
      if (parent.children[i].classList.contains(cls)) return parent.children[i];
    }
    return null;
  }
  function bind(topic) {
    var rec, owner = {}, mo = new MutationObserver(function (changes) {
      // Exiting and reopening the same preview must retire its first jump.
      if (st.jump && st.jump.preview && st.jump.ref.deref() === rec &&
          changes.some(function (m) { return m.attributeName === "data-overview-live" && m.oldValue !== null; })) st.jump = null;
      schedule();
    });
    function schedule() { window.wsWritePhase(apply, { owner: owner, key: "ask-jump" }); }
    function apply() {
      if (st.topics.get(topic) !== apply) return;
      mo.disconnect();
      if (!topic.isConnected) {
        if (rec) rec.off();
        rec = null;
        st.topics.delete(topic);
        if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(owner);
        return;
      }
      var host = child(topic, "gal-pbody") || topic;
      // A cloned shell has no live handlers or record for its copied UI.
      for (var i = host.children.length - 1; i >= 0; i--) {
        var node = host.children[i];
        if (node.classList.contains(UI) && (!rec || (node !== rec.bar && node !== rec.sentinel))) host.removeChild(node);
      }
      var stack = child(host, "wb-asks");
      var items = stack ? Array.prototype.slice.call(stack.querySelectorAll(ITEM_SEL)) : [];
      var asks = items.length ? stack : null;
      var show = asks || latestEntry(topic);
      if (rec && (!show || rec.asks !== asks)) { rec.off(); rec = null; }
      if (show) {
        if (!rec) rec = makeBar(topic, asks, schedule);
        place(rec, host, asks || child(host, "wb-treply"));
        if (asks) rec.renderBar(items);
      }
      mo.observe(topic, { childList: true, attributes: true, attributeOldValue: true,
        attributeFilter: ["class", "data-size", "data-max", "data-overview-live", "data-wb-virtual", "data-latest-message-entry"] });
      if (host !== topic) mo.observe(host, { childList: true });
      if (stack) mo.observe(stack, { childList: true, subtree: true, attributes: true,
        attributeFilter: ["class", "aria-pressed", "data-no", "data-id", "id", "data-assumed"] });
    }
    st.topics.set(topic, apply);
    return apply;
  }

  function place(rec, host, anchor) {
    if (!anchor) {
      if (!rec.sentinel) {
        rec.sentinel = d.createElement("div");
        rec.sentinel.className = "wb-pg-end " + UI;
        rec.sentinel.setAttribute("aria-hidden", "true");
      }
      anchor = rec.sentinel;
      if (anchor.parentNode !== host || anchor.nextElementSibling) host.appendChild(anchor);
    } else if (rec.sentinel) {
      if (rec.sentinel.parentNode) rec.sentinel.parentNode.removeChild(rec.sentinel);
      rec.sentinel = null;
    }
    if (rec.bar.parentNode !== host || rec.bar.nextElementSibling !== anchor) host.insertBefore(rec.bar, anchor);
    var root = scrollRoot(host);
    if (rec.anchor !== anchor || rec.root !== root) {
      unwatch(rec);
      rec.anchor = anchor;
      rec.root = root;
      st.byEl.set(rec.bar, rec);
      st.byEl.set(anchor, rec);
    }
    setVar(rec.bar, "--wb-pg-bot", clearOf(root, st.replyClear) + "px");
    rec.dirty = true;
    requestMeasure();
  }

  // One IntersectionObserver per scroller watches each bar and its following
  // flow slot against the scroller shortened by the reply clearance. Ignore
  // queued crossings from the old scroller after a move or a clearance change.
  function onCross(es, io) {
    var any = false;
    for (var i = 0; i < es.length; i++) {
      var rec = st.byEl.get(es[i].target);
      if (!rec || rec.stopped || rec.io !== io || scrollRoot(rec.bar) !== rec.root) continue;
      if (es[i].target === rec.anchor) rec.anchorIn = es[i].isIntersecting;
      rec.dirty = true;
      any = true;
    }
    if (any) requestMeasure();
  }
  function unwatch(rec) {
    if (st.byEl.get(rec.bar) === rec) st.byEl.delete(rec.bar);
    if (st.byEl.get(rec.anchor) === rec) st.byEl.delete(rec.anchor);
    rec.anchorIn = undefined;
    if (!rec.io) return;
    rec.io.unobserve(rec.bar);
    rec.io.unobserve(rec.anchor);
    var key = rec.root || d, e = st.ios.get(key);
    if (e && e.io === rec.io && --e.count === 0) {
      rec.io.disconnect();
      st.ios.delete(key);
    }
    rec.io = null;
  }
  function watch(rec, clear) {
    var key = rec.root || d, e = st.ios.get(key);
    if (e && e.clear !== clear) { e.io.disconnect(); e = null; }
    if (!e) {
      e = { count: 0, clear: clear, io: new window.IntersectionObserver(onCross,
        { root: key, rootMargin: "0px 0px " + (-clear) + "px 0px", threshold: [0, 0.99, 1] }) };
      st.ios.set(key, e);
    }
    if (rec.io === e.io) return;
    rec.io = e.io;
    rec.anchorIn = undefined;
    e.count++;
    rec.io.observe(rec.bar);
    rec.io.observe(rec.anchor);
  }

  // Read phase: the reply clearance, then each bar that a crossing, a
  // change or its stuck state marked (on a clearance change, also every bar
  // on the board scroller, the only one whose sticky line moved). Stuck:
  // the bar is shown, its bottom is on the sticky line of its scroller, and
  // its own slot (the anchor's top) lies below that line.
  //
  // The slot side comes from the anchor's last crossing (anchorIn), not from
  // comparing the two rects: at the moment the anchor undocks its top can
  // sit a fraction of a pixel under the line, which a rect tolerance reads
  // as docked, and as the anchor scrolls further down no new crossing fires
  // (the anchor stays outside, the bar stays whole on the line), so that
  // stuck bar would stay unflagged. The anchor's intersection with the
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
      var root = r.root;
      if (!r.dirty && !r.stuck && !boardRoot(root)) return;
      r.dirty = false;
      var line = clearOf(root, clear), stuck = false, h = 0;
      if (r.bar.isConnected && r.anchor.isConnected && scrollRoot(r.bar) === root) {
        if (window.IntersectionObserver) watch(r, line);
        var b = r.bar.getBoundingClientRect();
        if (b.width && b.height) {
          var bottom;
          if (root) {
            var rr = root.getBoundingClientRect();
            bottom = rr.top + root.clientTop + root.clientHeight;
          } else bottom = d.documentElement.clientHeight;
          h = b.height;
          var below = r.anchorIn === undefined ? b.bottom < r.anchor.getBoundingClientRect().top - 0.5 : !r.anchorIn;
          stuck = below && Math.abs(b.bottom - (bottom - line)) <= 1.5;
        }
      }
      st.pending.push({ rec: r, root: root, anchor: r.anchor, stuck: stuck, height: h });
    });
    st.measuredClear = clear;
    window.wsWritePhase(commit, { owner: st, key: "ask-jump-commit" });
  }
  function requestMeasure() { window.wsReadPhase(measure, mjob); }
  // Write phase: the clearance each bar sticks above, and the stuck state
  // (an attribute tests and styles key on) the capsule and reserve read.
  function commit() {
    var list = st.pending, clear = st.measuredClear || 0, moved = st.liftChanged;
    st.liftChanged = false;
    st.pending = [];
    if (clear !== st.replyClear) {
      st.replyClear = clear;
      // Only bars on the board scroller stick above the reply bar.
      st.bars.forEach(function (r) {
        if (r.stopped) return;
        var root = r.root;
        if (!boardRoot(root)) return;
        setVar(r.bar, "--wb-pg-bot", clearOf(root, clear) + "px");
        r.dirty = true;
      });
      requestMeasure();
    }
    list.forEach(function (x) {
      var r = x.rec;
      if (r.stopped || r.anchor !== x.anchor || r.root !== x.root || !r.bar.isConnected) return;
      r.height = x.height;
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

  // A topic observer cannot see its own removal. Watch direct child lists
  // along mounted paths once, without subscribing to history subtree churn.
  // Reparented panes may also change scrollers without changing the topic.
  function trackMount(topic) {
    if (!st.moves) {
      st.paths = new WeakSet();
      st.moves = new MutationObserver(function (ms) {
        for (var i = 0; i < ms.length; i++) {
          var removed = ms[i].removedNodes;
          for (var j = 0; j < removed.length; j++) {
            if (!st.paths.has(removed[j])) continue;
            window.wsWritePhase(checkMounts, { owner: st, key: "ask-pager-moves" });
            return;
          }
        }
      });
    }
    st.paths.add(topic);
    for (var p = topic.parentNode; p; p = p.parentNode) {
      if (st.paths.has(p)) continue;
      st.moves.observe(p, { childList: true });
      st.paths.add(p);
    }
  }
  function checkMounts() {
    st.bars.slice().forEach(function (r) {
      if (r.topic.isConnected) trackMount(r.topic);
      if (!r.topic.isConnected || r.root !== scrollRoot(r.bar)) st.topics.get(r.topic)();
    });
    report();
  }

  // Bind once per topic in, at or around the supplied scopes. A new history
  // row only refreshes its own topic, even when several rows arrive together.
  function scan(roots) {
    roots = Array.isArray(roots) ? roots : [roots];
    var found = new Set();
    roots.forEach(function (root) {
      var scope = root && root.querySelectorAll ? root : d;
      if (scope !== d && !scope.isConnected) return;
      var around = scope.closest && scope.closest("section.topic");
      if (around && !around.hasAttribute("data-overview-placeholder")) found.add(around);
      else Array.prototype.forEach.call(scope.querySelectorAll("section.topic"), function (topic) {
        if (topic.isConnected && !topic.hasAttribute("data-overview-placeholder")) found.add(topic);
      });
    });
    found.forEach(function (topic) {
      var apply = st.topics.get(topic) || bind(topic);
      apply();
    });
    // A dead viewport may have dropped the last reserve, even on an empty board.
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
