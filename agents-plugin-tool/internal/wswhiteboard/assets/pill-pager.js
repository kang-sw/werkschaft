;(function () {
  // Open-question pager dock. Each topic's live ask stack (.wb-asks) becomes
  // a dock stuck to the bottom of the board that pages its asks sideways
  // with snap scrolling. Every ask stays mounted as a direct child of
  // .wb-asks (the board-json patcher indexes those children, and the reply
  // form reads them); the pager only places each one on a page through
  // inline CSS variables, and its own bar and page marks carry the
  // client-only wb-pg-ui class the patcher skips. Pages pack greedily in
  // creation order within a viewport-height budget, at least one ask (or ask
  // group) per page at its natural height. Grouping is recomputed only when
  // a stack is bound, when its ask list changes, or when the viewport
  // crosses a height bucket; a size change only re-stacks asks within their
  // page, and answering never regroups or turns the page. The dashboard
  // re-runs this after every board swap, so a re-run refreshes the docks it
  // already holds and drops the ones whose stack left the document.
  var d = document;
  if (!window.wsReadPhase || !window.wsWritePhase || !window.ResizeObserver || !window.IntersectionObserver) return;
  var st = window.wbAskPager || (window.wbAskPager = {});
  if (!st.docks) st.docks = [];
  if (!st.collapsed) st.collapsed = {};
  var UI = "wb-pg-ui", GAP = 8, PAD = 4 + 12, BAR = 36;
  var ITEM_SEL = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
  var CHEV = '<svg class="wb-pg-chev" viewBox="0 0 24 24" aria-hidden="true"><path d="M6 9l6 6 6-6"/></svg>';
  var PREV = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M15 6l-6 6 6 6"/></svg>';
  var NEXT = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 6l6 6-6 6"/></svg>';

  // Shared whiteboard assets also run on pages that ship no i18n script
  // (window.wsT), so labels fall back to English there.
  var EN = {
    "js.pill.dock.next": "Next page", "js.pill.dock.page": "Page {0}", "js.pill.dock.prev": "Previous page",
    "js.pill.dock.progress": "{0}/{1} answered", "js.pill.dock.title": "Open questions {0}",
    "js.pill.dock.toggle": "Collapse or expand open questions"
  };
  function tr(key) {
    if (typeof window.wsT === "function") return window.wsT.apply(null, arguments);
    var a = arguments;
    return (EN[key] || key).replace(/\{(\d+)\}/g, function (m, i) { return Number(i) + 1 < a.length ? String(a[Number(i) + 1]) : m; });
  }

  // A short pane gets a short page: the budget steps with the viewport
  // height, so only a real breakpoint change regroups.
  function budget(vh) { return vh < 560 ? 160 : vh < 760 ? 220 : vh < 1000 ? 300 : 380; }

  function isUI(el) { return !!(el && el.classList && el.classList.contains(UI)); }
  function unitsOf(asks) {
    var out = [];
    for (var el = asks.firstElementChild; el; el = el.nextElementSibling) if (!isUI(el)) out.push(el);
    return out;
  }
  function itemsOf(unit) {
    var out = unit.matches && unit.matches(ITEM_SEL) ? [unit] : [];
    return out.concat(Array.prototype.slice.call(unit.querySelectorAll(ITEM_SEL)));
  }
  // The ask list the grouping depends on: each unit and the asks it holds.
  function signature(units) {
    return units.map(function (u) {
      return (u.id || u.className) + ":" + itemsOf(u).map(function (el) { return el.getAttribute("data-id") || el.id; }).join(",");
    }).join("|");
  }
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
  function topicKey(asks) {
    var t = asks.closest && asks.closest("section.topic");
    return t ? (t.getAttribute("data-topic") || t.id || "") : "";
  }
  function setVar(el, k, v) { if (el.style.getPropertyValue(k) !== v) el.style.setProperty(k, v); }

  function bind(asks) {
    var p = {
      asks: asks, owner: {}, units: [], sig: null, bucket: 0, pages: [], pageOf: new Map(), heights: new Map(),
      width: 0, page: 0, want: null, dockH: 0, stopped: false, segs: null, dirtyList: true, seen: new WeakSet()
    };
    var key = topicKey(asks);
    var bar = d.createElement("div");
    bar.className = "wb-pg-bar " + UI;
    bar.innerHTML = '<button type="button" class="wb-pg-tog" aria-expanded="true"><span class="wb-pg-t"></span>' + CHEV + '</button>' +
      '<span class="wb-pg-strip"></span><span class="wb-pg-prog"></span><span class="wb-pg-sp"></span><span class="wb-pg-num"></span>' +
      '<button type="button" class="wb-pg-nav wb-pg-prev">' + PREV + '</button><button type="button" class="wb-pg-nav wb-pg-next">' + NEXT + '</button>';
    var tog = bar.querySelector(".wb-pg-tog"), title = bar.querySelector(".wb-pg-t"), strip = bar.querySelector(".wb-pg-strip");
    var prog = bar.querySelector(".wb-pg-prog"), num = bar.querySelector(".wb-pg-num");
    var prev = bar.querySelector(".wb-pg-prev"), next = bar.querySelector(".wb-pg-next");
    tog.title = tr("js.pill.dock.toggle");
    prev.title = tr("js.pill.dock.prev");
    next.title = tr("js.pill.dock.next");
    prev.setAttribute("aria-label", prev.title);
    next.setAttribute("aria-label", next.title);
    var marks = [];

    function schedule() { if (!p.stopped) window.wsWritePhase(apply, { owner: p.owner, key: "ask-pager" }); }
    function relist() { p.dirtyList = true; schedule(); }
    p.schedule = schedule;
    p.relist = relist;
    function go(page, smooth) { p.want = { page: page, smooth: smooth }; schedule(); }

    var ro = new ResizeObserver(function (es) {
      for (var i = 0; i < es.length; i++) {
        var e = es[i], b = e.borderBoxSize && e.borderBoxSize[0];
        if (e.target === asks) p.width = b ? b.inlineSize : e.contentRect.width;
        else p.heights.set(e.target, b ? b.blockSize : e.contentRect.height);
      }
      schedule();
    });
    ro.observe(asks);
    var io = new IntersectionObserver(function (es) {
      for (var i = 0; i < es.length; i++) {
        var at = marks.indexOf(es[i].target);
        if (at >= 0 && es[i].isIntersecting && at !== p.page) { p.page = at; schedule(); }
      }
    }, { root: asks, threshold: 1 });
    // Ask list and answer state; the pager's own bar, marks and variables
    // are not watched (style and data-wb-pg* are outside the filter).
    var mo = new MutationObserver(function (ms) {
      for (var i = 0; i < ms.length; i++) {
        var m = ms[i], t = m.target;
        if (t.closest && t.closest("." + UI)) continue;
        if (m.type === "childList") {
          var own = true, lists = [m.addedNodes, m.removedNodes];
          for (var l = 0; l < 2 && own; l++) for (var j = 0; j < lists[l].length; j++) if (!isUI(lists[l][j])) { own = false; break; }
          if (own) continue;
          relist();
          return;
        }
        if (m.attributeName === "data-id") { relist(); return; }
        schedule();
      }
    });
    mo.observe(asks, { childList: true, subtree: true, attributes: true, attributeFilter: ["class", "aria-pressed", "data-no", "data-id"] });
    function onInput() { schedule(); }
    asks.addEventListener("change", onInput);
    asks.addEventListener("input", onInput);
    // A ask focused off-page (a jump focuses without scrolling) turns to its page.
    function onFocus(e) {
      var u = e.target;
      while (u && u.parentElement !== asks) u = u.parentElement;
      if (!u || isUI(u) || !p.pageOf.has(u)) return;
      var pg = p.pageOf.get(u);
      if (pg !== p.page) go(pg, false);
    }
    asks.addEventListener("focusin", onFocus);
    function onClick(e) {
      var b = e.target.closest ? e.target.closest("button") : null;
      if (!b || !bar.contains(b)) { schedule(); return; }
      if (b === tog) {
        st.collapsed[key] = !st.collapsed[key];
        schedule();
      } else if (b === prev) go(Math.max(0, p.page - 1), true);
      else if (b === next) go(Math.min(p.pages.length - 1, p.page + 1), true);
      else if (b.hasAttribute("data-pg")) go(Number(b.getAttribute("data-pg")) || 0, true);
    }
    asks.addEventListener("click", onClick);
    var offNotes = window.WsBoardNotes && window.WsBoardNotes.subscribe ? window.WsBoardNotes.subscribe(schedule) : null;

    function regroup(units) {
      var cap = p.bucket, anchor = p.pages[p.page] ? p.pages[p.page][0] : null;
      var pages = [], cur = [], h = 0;
      units.forEach(function (u) {
        var uh = p.heights.get(u) || 0;
        if (cur.length && h + GAP + uh > cap) { pages.push(cur); cur = []; h = 0; }
        h += (cur.length ? GAP : 0) + uh;
        cur.push(u);
      });
      if (cur.length) pages.push(cur);
      p.pages = pages;
      p.pageOf = new Map();
      pages.forEach(function (pg, i) { pg.forEach(function (u) { p.pageOf.set(u, i); }); });
      var keep = anchor && p.pageOf.has(anchor) ? p.pageOf.get(anchor) : Math.min(p.page, pages.length - 1);
      if (keep !== p.page || !p.want) p.want = { page: Math.max(0, keep), smooth: false };
      while (marks.length > pages.length) io.unobserve(marks.pop().wbRemove());
      while (marks.length < pages.length) {
        var mk = d.createElement("span");
        mk.className = "wb-pg-mark " + UI;
        mk.setAttribute("aria-hidden", "true");
        mk.wbRemove = function () { if (this.parentNode) this.parentNode.removeChild(this); return this; };
        setVar(mk, "--wb-pg-i", String(marks.length));
        asks.appendChild(mk);
        marks.push(mk);
        io.observe(mk);
      }
      p.segs = null;
    }

    function renderBar(units, collapsed) {
      var items = [], counts = { ans: 0 };
      if (!p.segs) {
        strip.textContent = "";
        p.segs = p.pages.map(function (pg, i) {
          var b = d.createElement("button");
          b.type = "button";
          b.className = "wb-pg-pg";
          b.setAttribute("data-pg", String(i));
          b.title = tr("js.pill.dock.page", i + 1);
          b.setAttribute("aria-label", b.title);
          var dots = [];
          pg.forEach(function (u) {
            itemsOf(u).forEach(function (el) {
              var dot = d.createElement("i");
              dot.className = "wb-pg-dot";
              b.appendChild(dot);
              dots.push({ el: el, dot: dot });
            });
          });
          strip.appendChild(b);
          return { btn: b, dots: dots };
        });
      }
      p.segs.forEach(function (s, i) {
        s.btn.toggleAttribute("data-on", i === p.page);
        s.dots.forEach(function (x) {
          var k = state(x.el);
          if (k === "ans") counts.ans++;
          items.push(x.el);
          var cls = "wb-pg-dot" + (k === "open" ? "" : " wb-pg-" + k);
          if (x.dot.className !== cls) x.dot.className = cls;
        });
      });
      var t = tr("js.pill.dock.title", items.length);
      if (title.textContent !== t) title.textContent = t;
      var pr = tr("js.pill.dock.progress", counts.ans, items.length);
      if (prog.textContent !== pr) prog.textContent = pr;
      var many = p.pages.length > 1;
      var n = many ? (p.page + 1) + "/" + p.pages.length : "";
      if (num.textContent !== n) num.textContent = n;
      num.hidden = prev.hidden = next.hidden = !many;
      strip.hidden = !many && items.length < 2;
      prev.disabled = p.page <= 0;
      next.disabled = p.page >= p.pages.length - 1;
      tog.setAttribute("aria-expanded", String(!collapsed));
    }

    function apply() {
      if (p.stopped) return;
      if (!asks.isConnected) { off(); return; }
      var units = unitsOf(asks);
      if (bar.parentNode !== asks || asks.firstElementChild !== bar) asks.insertBefore(bar, asks.firstChild);
      units.forEach(function (u) { if (!p.seen.has(u)) { p.seen.add(u); ro.observe(u); } });
      p.units.forEach(function (u) { if (units.indexOf(u) < 0) { ro.unobserve(u); p.seen.delete(u); p.heights.delete(u); } });
      p.units = units;
      var cap = budget(st.vh || 0), sig = p.dirtyList || cap !== p.bucket ? signature(units) : p.sig;
      if (sig !== p.sig || cap !== p.bucket) {
        var measured = units.every(function (u) { return p.heights.has(u); });
        if (!measured || !st.vh) { if (!asks.hasAttribute("data-wb-pg")) asks.setAttribute("data-wb-pg", "measure"); return; }
        p.dirtyList = false;
        p.sig = sig;
        p.bucket = cap;
        regroup(units);
      }
      p.dirtyList = false;
      if (!p.pages.length) return;
      if (p.want) {
        p.page = Math.max(0, Math.min(p.pages.length - 1, p.want.page));
      } else if (p.page >= p.pages.length) p.page = p.pages.length - 1;
      // Stack each page's asks; a page is as tall as its asks.
      var heights = p.pages.map(function (pg, i) {
        var y = 0;
        pg.forEach(function (u, j) {
          if (j) y += GAP;
          setVar(u, "--wb-pg-i", String(i));
          setVar(u, "--wb-pg-y", y + "px");
          y += p.heights.get(u) || 0;
        });
        return y;
      });
      var collapsed = !!st.collapsed[key];
      var dockH = BAR + (collapsed ? 0 : PAD + heights[p.page]);
      setVar(asks, "--wb-pg-n", String(p.pages.length));
      setVar(asks, "--wb-pg-h", dockH + "px");
      setVar(asks, "--wb-pg-bot", st.replyClear ? st.replyClear + "px" : "0px");
      // A dock taller than most of the pane would hide its own top while
      // stuck, so it stays in the flow instead.
      var tall = dockH > (st.vh || 0) * 0.6;
      asks.toggleAttribute("data-wb-pg-flow", tall);
      asks.toggleAttribute("data-wb-pg-collapsed", collapsed);
      if (asks.getAttribute("data-wb-pg") !== "on") asks.setAttribute("data-wb-pg", "on");
      renderBar(units, collapsed);
      if (p.want && p.width) {
        var w = p.want;
        p.want = null;
        if (typeof asks.scrollTo === "function") asks.scrollTo({ left: w.page * p.width, behavior: w.smooth ? "smooth" : "auto" });
        else asks.scrollLeft = w.page * p.width;
      }
      var h = tall ? 0 : dockH;
      if (h !== p.dockH) {
        p.dockH = h;
        report();
        if (window.wbPill && window.wbPill.update) window.wbPill.update();
      }
    }

    function off() {
      if (p.stopped) return;
      p.stopped = true;
      if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(p.owner);
      ro.disconnect();
      io.disconnect();
      mo.disconnect();
      asks.removeEventListener("change", onInput);
      asks.removeEventListener("input", onInput);
      asks.removeEventListener("focusin", onFocus);
      asks.removeEventListener("click", onClick);
      if (typeof offNotes === "function") offNotes();
      if (asks.isConnected) {
        if (bar.parentNode) bar.parentNode.removeChild(bar);
        marks.forEach(function (mk) { mk.wbRemove(); });
        p.units.forEach(function (u) { u.style.removeProperty("--wb-pg-i"); u.style.removeProperty("--wb-pg-y"); });
        ["--wb-pg-n", "--wb-pg-h", "--wb-pg-bot"].forEach(function (k) { asks.style.removeProperty(k); });
        ["data-wb-pg", "data-wb-pg-flow", "data-wb-pg-collapsed"].forEach(function (k) { asks.removeAttribute(k); });
      }
      asks.wbPager = null;
      p.dockH = 0;
      report();
    }
    p.off = off;
    asks.wbPager = p;
    asks.insertBefore(bar, asks.firstChild);
    asks.setAttribute("data-wb-pg", "measure");
    schedule();
    return p;
  }

  // The tallest stuck dock is the board's bottom reserve: the open-question
  // pill floats above it and the anchor keeps cards clear of it.
  function report() {
    var max = 0;
    st.docks = st.docks.filter(function (p) { return !p.stopped; });
    st.docks.forEach(function (p) { if (p.dockH > max) max = p.dockH; });
    if (max === st.reported) return;
    st.reported = max;
    var vp = window.WsBoardViewport;
    if (vp && vp.recordViewportSizes) vp.recordViewportSizes({ dock: max });
  }
  st.dockReserve = function () { return st.reported || 0; };

  // Viewport height (the page budget) and the sticky reply bar the dock
  // clears are read in a read phase; a change refreshes every dock.
  var vjob = { owner: st, key: "ask-pager-viewport" };
  function measureViewport() {
    window.wsReadPhase(function () {
      var vh = window.innerHeight || 0, reply = d.querySelector(".r-board .reply");
      var rh = reply ? reply.offsetHeight : 0;
      var clear = rh ? rh + 16 : 0;
      if (vh === st.vh && clear === st.replyClear) return;
      st.vh = vh;
      st.replyClear = clear;
      st.docks.forEach(function (p) { p.schedule(); });
    }, vjob);
  }

  function scan(root) {
    var scope = root && root.querySelectorAll ? root : d;
    var found = Array.prototype.slice.call(scope.querySelectorAll(".wb-asks"));
    if (scope.matches && scope.matches(".wb-asks")) found.unshift(scope);
    st.docks.forEach(function (p) { if (!p.asks.isConnected) p.off(); });
    st.docks = st.docks.filter(function (p) { return !p.stopped; });
    found.forEach(function (asks) {
      if (asks.wbPager && !asks.wbPager.stopped) { asks.wbPager.relist(); return; }
      st.docks.push(bind(asks));
    });
    measureViewport();
  }
  st.scan = scan;

  if (!st.onResize) {
    st.onResize = function () { if (st.measure) st.measure(); };
    window.addEventListener("resize", st.onResize);
  }
  st.measure = measureViewport;
  ;(function (bindBoard) {
    if (!bindBoard || bindBoard.wbAskPagerBound) return;
    window.wbBindBoard = function (node) {
      bindBoard(node);
      var pager = window.wbAskPager;
      if (pager && pager.scan) window.wsWritePhase(function () { pager.scan(d); }, { owner: pager, key: "ask-pager-scan" });
    };
    window.wbBindBoard.wbAskPagerBound = true;
  })(window.wbBindBoard);
  window.wsWritePhase(function () { scan(d); }, { owner: st, key: "ask-pager-scan" });
})();
