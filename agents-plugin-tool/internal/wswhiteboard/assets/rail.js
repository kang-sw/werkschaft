;(function () {
  // Topic rail. The topic being read keeps its head (.tophead: its title bar,
  // note, and summary line) stuck at the top of the board's scroll area
  // (position: sticky, under .wb-rail). A host can rail other board nodes
  // beside the topics (items, below). The dashboard re-runs this after every
  // board swap (wbForm), so it tears down what the previous run attached.
  // The rail also publishes the offsets the open-question pill clears
  // (offsets, below).
  var d = document;
  if (!window.requestAnimationFrame) return;
  // host carries the rail class and holds the topics. The rail's offsets go
  // on the elements that read them, not on host (offsets, below).
  var host = d.getElementById("bcol"), box = host;
  var sessionID = d.documentElement && d.documentElement.getAttribute ?
    (d.documentElement.getAttribute("data-rid") || d.documentElement.getAttribute("data-wb-reply") || "") : "";
  var st = window.wbRail || (window.wbRail = {});
  if (!box) {
    if (st.host && st.host.isConnected === false && st.off) st.off();
    return;
  }
  if (window.wbBindBoard && !window.wbBindBoard.wbRailBound) {
    var bindBoard = window.wbBindBoard;
    window.wbBindBoard = function (node) {
      bindBoard(node);
      if (window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
    };
    window.wbBindBoard.wbRailBound = true;
  }
  if (st.host && (st.host !== host || st.sessionID !== sessionID)) {
    if (st.off) st.off();
  } else if (st.host === host && st.sessionID === sessionID && st.refresh) {
    st.refresh();
    return;
  } else if (st.off) st.off();
  st.host = host;
  st.sessionID = sessionID;
  host.classList.add("wb-rail");

  // The box scrolls on its own in the dashboard's board column; otherwise
  // (the board-first page, the full page) the window scrolls.
  var setupCancelled = false;
  st.off = function () {
    setupCancelled = true;

  };
  function setup() {
    if (setupCancelled) return;
  var root = /auto|scroll/.test(getComputedStyle(box).overflowY) ? box : null;
  var scroller = root || window;
  // A sticky inset counts from the scroll container's padding edge.
  var padTop = root ? parseFloat(getComputedStyle(root).paddingTop) || 0 : 0;

  // inset is the room the host keeps at the top of its scroll area for a
  // sticky row of its own (--wb-rail-inset on the host, in px; the
  // dashboard's board header row): the current head sticks below it. Cache it
  // between size/input changes; the host can publish it after the rail has
  // started.
  var topics = [], found = [], dirty = true, fresh = false, last = "", stuck = null, raf = 0, inset = 0, insetDirty = true, stopped = false;
  function readInset() {
    if (!insetDirty) return;
    var cs = getComputedStyle(host);
    inset = parseFloat(cs.getPropertyValue("--wb-rail-inset")) || 0;
    padTop = root ? parseFloat((root === host ? cs : getComputedStyle(root)).paddingTop) || 0 : 0;
    insetDirty = false;
  }
  function viewTop() { return (root ? root.getBoundingClientRect().top + padTop : 0) + inset; }

  // The rail's items are the board's topics and any other node the host
  // marks with data-rail (its key, unique among the marked nodes), in board
  // order; an item with no height (hidden) is left out. A topic's head is the
  // sticky unit (stickOf); a marked node's data-rail-bar is its own head.
  var ITEMS = "section.topic[data-topic], [data-rail]";
  function isTopic(t) { return t.hasAttribute("data-topic"); }
  function stickOf(t) { return t.querySelector(isTopic(t) ? ":scope > .tophead" : "[data-rail-bar]"); }
  function keyOf(t) { return isTopic(t) ? t.getAttribute("data-topic") : "\u0001" + t.getAttribute("data-rail"); }


  var panelRows = [], panelDirty = true, panelStuck = null, panelHeadH = 0;
  var panelSizeCache = new WeakMap();
  var scrollSeen = false, deferredFrames = 0, DEFER_FRAMES = 6;
  // A paired card (div.entry-panel) folds from its head button; its tools
  // share the head's row, so they stick and compact with it.
  var OPEN_PANELS = 'details.entry-panel[open]:not([data-max]), div.entry-panel[data-open]:not([data-max]):not(.msg)';
  function headOf(p) { return p.querySelector(p.tagName === 'DETAILS' ? ':scope > summary' : ':scope > .entry-panel-head'); }
  function toolsOf(p) { return p.tagName === 'DETAILS' ? null : p.querySelector(':scope > .entry-panel-tools'); }
  function panelOpen(p) { return p.tagName === 'DETAILS' ? p.open : p.hasAttribute('data-open'); }
  // Capture the complete inventory before inserting any header probes.
  function readPanels() {
    var scroll = root ? root.scrollTop : window.scrollY;
    var origin = root ? root.getBoundingClientRect().top : 0;
    var pending = [], inventory = [];
    Array.prototype.forEach.call(host.querySelectorAll(OPEN_PANELS), function (p) {
      var sum = headOf(p), tools = toolsOf(p);
      if (!sum || p.isConnected === false) return;
      if (p.checkVisibility && !p.checkVisibility({ contentVisibilityAuto: true })) return;
      var r = p.getBoundingClientRect(), a = p.parentElement.getBoundingClientRect();
      var topic = p.closest('section.topic'), head = topic && topic.querySelector(':scope > .tophead');
      var key = sum.innerHTML + '\n' + p.className + '\n' + sum.className.replace(/\bwb-panel-stuck\b/g, '').trim() +
        (tools ? '\n' + tools.innerHTML : '');
      var cached = panelSizeCache.get(p);
      inventory.push({ panel: p, sum: sum, tools: tools, start: a.top - origin + scroll,
        end: r.bottom - origin + scroll, headH: head ? head.offsetHeight : 0 });
      if (!cached || cached.width !== r.width || cached.key !== key)
        pending.push({ panel: p, sum: sum, tools: tools, width: r.width, key: key });
    });
    return { pending: pending, inventory: inventory };
  }
  function measurePanels(pending) {
    pending.forEach(function (item) {
      item.probes = [false, true].map(function (compact) {
        var probe = item.panel.cloneNode(false), copy = item.sum.cloneNode(true);
        probe.removeAttribute('id');
        probe.style.cssText = 'position:absolute;visibility:hidden;pointer-events:none;box-sizing:border-box;margin:0;width:' + item.width + 'px';
        copy.classList.toggle('wb-panel-stuck', compact);
        probe.appendChild(copy);
        if (item.tools) probe.appendChild(item.tools.cloneNode(true));
        item.panel.parentElement.appendChild(probe);
        return probe;
      });
    });
    // A paired probe holds the whole head row (head and tools), so its own
    // height is the row's; a details probe measures its summary.
    function rowH(probe, paired) { return (paired ? probe : probe.firstElementChild).getBoundingClientRect().height; }
    pending.forEach(function (item) {
      var resting = rowH(item.probes[0], !!item.tools);
      var compact = rowH(item.probes[1], !!item.tools);
      panelSizeCache.set(item.panel, { width: item.width, key: item.key,
        comp: Math.max(0, resting - compact), compact: compact });
    });
    pending.forEach(function (item) {
      item.probes.forEach(function (probe) { probe.remove(); });
    });
  }
  function clearPanel(sum) {
    if (!sum) return;
    sum.classList.remove('wb-panel-stuck');
    if (sum.parentElement) sum.parentElement.style.removeProperty('--wb-stuck-comp');
  }
  function finishPanels(pass) {
    measurePanels(pass.pending);
    panelRows = pass.inventory.filter(function (r) {
      var sizes = panelSizeCache.get(r.panel);
      if (!sizes || r.panel.isConnected === false || r.end <= r.start) return false;
      r.comp = sizes.comp; r.compact = sizes.compact;
      return true;
    });
    panelRows.sort(function (a, b) { return (a.start - a.headH) - (b.start - b.headH); });
    observeLayoutTargets();
  }
  function drawPanels(line, publishOffsets, deferred) {
    var lo = 0, hi = panelRows.length;
    while (lo < hi) {
      var mid = (lo + hi) >>> 1;
      if (panelRows[mid].start - panelRows[mid].headH <= line) lo = mid + 1;
      else hi = mid;
    }
    // The latest start can belong to a short/non-qualifying panel. Search
    // earlier cached intervals too; this path performs no layout reads.
    var row = null, next = null;
    while (lo > 0) {
      var candidate = panelRows[--lo];
      if (candidate.panel.isConnected === false) continue;
      if (panelOpen(candidate.panel) && candidate.start + candidate.comp <= line + candidate.headH &&
          candidate.end > candidate.start + candidate.comp + candidate.compact && candidate.end > line + candidate.headH) {
        row = candidate; next = row.sum; break;
      }
    }
    // Refresh may clear the inventory while the connected stuck head survives.
    var keepStuck = deferred && !row && panelStuck && panelStuck.isConnected !== false &&
      (!host.contains || host.contains(panelStuck)) &&
      !panelRows.some(function (r) { return r.sum === panelStuck; });
    if (keepStuck) next = panelStuck;
    else panelHeadH = row ? row.compact : 0;
    (window.wsWritePhase || function (f) { f(); })(function () {
      if (stopped) return;
      if (publishOffsets) panelRows.forEach(function (r) {
        put(r.sum, '--wb-rail-top', inset + 'px');
        put(r.sum, '--wb-topic-head-h', r.headH + 'px');
        if (r.tools) {
          put(r.tools, '--wb-rail-top', inset + 'px');
          put(r.tools, '--wb-topic-head-h', r.headH + 'px');
        }
      });
      if (next && !keepStuck) next.parentElement.style.setProperty('--wb-stuck-comp', row.comp + 'px');
      if (panelStuck !== next) {
        clearPanel(panelStuck);
        if (next) next.classList.add('wb-panel-stuck');
        panelStuck = next;
      }
      if (panelDirty && !stopped) kick();
    });
  }
  var freeWinKey = "", freeWinChanged = false;
  function run() {
    var scrollFrame = scrollSeen; scrollSeen = false;
    raf = 0;
    if (stopped) return;
    readInset();
    var deferred = panelDirty && scrollFrame && deferredFrames < DEFER_FRAMES;
    var pass = null;
    if (deferred) deferredFrames++;
    else if (panelDirty) {
      deferredFrames = 0;
      panelDirty = false;
      pass = readPanels();
    }
    var line = (root ? root.scrollTop : window.scrollY) + padTop + inset;
    var state = readTopics();
    function finish() {
      if (stopped) return;
      if (pass) finishPanels(pass);
      drawPanels(line, !!pass, deferred);
      draw(state);
    }
    // Probes run after this round's other readers, before sticky writes publish.
    if (pass && pass.pending.length && window.wsReadPhase) window.wsReadPhase(finish);
    else finish();
  }
  function readTopics() {
    var freeInfo = (host.hasAttribute && host.hasAttribute("data-board-free") && window.WsBoardAnchor && window.WsBoardAnchor.windowInfo) ? window.WsBoardAnchor.windowInfo() : null;
    if (freeInfo && !freeInfo.active) freeInfo = null;
    if (freeInfo) {
      var list = freeInfo.list || [], railList = freeInfo.railList || [];
      var start = Math.max(0, freeInfo.start || 0), end = Math.min(list.length - 1, freeInfo.end != null ? freeInfo.end : -1);
      var offBefore = freeInfo.railBefore && start < freeInfo.railBefore.length ? freeInfo.railBefore[start] : 0;
      var winTopics = [], winRects = [], winRailIdx = [], rIdx = offBefore;
      for (var wi = start; wi <= end; wi++) {
        var c = list[wi];
        if (!c || !(c.hasAttribute("data-topic") || c.hasAttribute("data-rail"))) continue;
        var wr = c.getBoundingClientRect();
        if (wr.height) { winTopics.push(c); winRects.push(wr); winRailIdx.push(rIdx); }
        rIdx++;
      }
      var nextFreeWinKey = start + ":" + end + ":" + winTopics.length;
      if (nextFreeWinKey !== freeWinKey) { freeWinKey = nextFreeWinKey; freeWinChanged = true; }
      found = winTopics;
      dirty = false;
      topics = railList;
      var wn = winTopics.length;
      if (!wn || !railList.length) return null;
      var fvt = viewTop(), fi = -1;
      for (var fk = 0; fk < wn && winRects[fk].top <= fvt + 1; fk++) fi = fk;
      var curLocal = fi >= 0 && winRects[fi].bottom > fvt + 1 ? fi : -1;
      var fcur = curLocal >= 0 ? winRailIdx[curLocal] : -1;
      var fabove = fcur >= 0 ? fcur : (fi >= 0 ? winRailIdx[fi] + 1 : offBefore);
      var fbar = curLocal >= 0 ? stickOf(winTopics[curLocal]) : null;
      var fbarOff = 0;
      if (!fbar && fabove === 0 && winRects[0].top > fvt + 1) {
        var fcap0 = winTopics[0].getAttribute && winTopics[0].getAttribute("data-anchor-cap");
        if (fcap0 !== "rail0" && (fcap0 === "0" || winRects[0].top <= fvt + 16)) {
          fbar = stickOf(winTopics[0]);
          fbarOff = Math.max(0, Math.round(winRects[0].top - fvt));
        }
      }
      return {
        cur: fcur,
        bar: fbar,
        barH: fbar ? fbar.offsetHeight : 0,
        barOff: fbarOff,
        stuck: curLocal >= 0 && winRects[curLocal].top < fvt - 0.5
      };
    }
    freeWinKey = "";
    if (dirty) { found = Array.prototype.slice.call(box.querySelectorAll(ITEMS)); dirty = false; fresh = true; }
    var rects = [];
    topics = [];
    found.forEach(function (t) { var r = t.getBoundingClientRect(); if (r.height) { topics.push(t); rects.push(r); } });
    var n = topics.length;
    // Nothing rendered (the board tab is hidden) or nothing to rail.
    if (!n) return null;
    var vt = viewTop();
    // i is the last topic whose top has reached where its head sticks; it is
    // current while its card still spans that line, and otherwise (the gap
    // after it, or past the last topic) every topic up to it is above.
    var i = -1;
    for (var k = 0; k < n && rects[k].top <= vt + 1; k++) i = k;
    var cur = i >= 0 && rects[i].bottom > vt + 1 ? i : -1;
    var above = cur >= 0 ? cur : i + 1;
    var bar = cur >= 0 ? stickOf(topics[cur]) : null;
    var barOff = 0;
    if (!bar && above === 0 && rects[0].top > vt + 1) {
      var cap0 = topics[0].getAttribute && topics[0].getAttribute("data-anchor-cap");
      if (cap0 !== "rail0" && (cap0 === "0" || rects[0].top <= vt + 16)) {
        bar = stickOf(topics[0]);
        barOff = Math.max(0, Math.round(rects[0].top - vt));
      }
    }
    return {
      cur: cur,
      // The current head sits at the stick line; it is stuck (and casts its
      // shadow) once its card's top has passed that line.
      bar: bar,
      barH: bar ? bar.offsetHeight : 0,
      barOff: barOff,
      stuck: cur >= 0 && rects[cur].top < vt - 0.5
    };
  }

  var drawState = null, drawQueued = false;
  function draw(s) {
    // Measurements above share the session's read pass; sticky classes and
    // offsets publish only after the remaining geometry readers have run.
    drawState = s;
    if (drawQueued) return;
    drawQueued = true;
    (window.wsWritePhase || function (f) { f(); })(function () {
      drawQueued = false;
      if (!stopped) publish(drawState);
    });
  }
  function publish(s) {
    var key = s ? [inset, s.stuck, names([s.cur])].join("|") : "" + inset;
    var nextH = inset + (s ? (s.barOff || 0) + (s.barH || 0) : 0) + panelHeadH + "px";
    // A re-queried board can hold heads that never got the offset, and the
    // current head may have changed height (a note opened, a summary line
    // wrapping) or shifted near the top of the board.
    if (key === last) {
      var hChanged = vals.h !== nextH;
      if (hChanged) vals.h = nextH;
      if (fresh || hChanged || freeWinChanged) { freeWinChanged = false; offsets(); }
      return;
    }
    last = key;
    var shadow = s && s.stuck ? s.bar : null;
    if (stuck !== shadow) {
      if (stuck) stuck.classList.remove("wb-stuck");
      if (shadow) shadow.classList.add("wb-stuck");
      stuck = shadow;
    }
    vals.top = inset + "px";
    vals.h = nextH;
    offsets();
  }

  // offsets puts the rail's offsets on the elements that read them: every
  // item's sticking head gets --wb-rail-top (where it sticks, under the
  // host's own sticky rule), the open-question pill's top wrapper
  // --wb-rail-h (the inset and the current head), and its bottom wrapper
  // --wb-rail-bot (extra bottom clearance; none now, pill.js adds the reply
  // bar's own). Never on host: a custom property there is inherited by every
  // node of the board, so each write restyled the whole board. A value an
  // element already holds is not written again.
  var vals = { top: "0px", h: "0px", bot: "0px" };
  function put(el, name, v) {
    if (!el) return;
    var had = el.wbRail || (el.wbRail = {});
    if (had[name] === v) return;
    had[name] = v;
    el.style.setProperty(name, v);
  }
  function offsets() {
    fresh = false;
    freeWinChanged = false;
    found.forEach(function (t) { put(stickOf(t), "--wb-rail-top", vals.top); });
    put(host.querySelector(".oq-wrap.wb-oq-top"), "--wb-rail-h", vals.h);
    put(host.querySelector(".oq-wrap.wb-oq-bot"), "--wb-rail-bot", vals.bot);
  }
  // The keys of the items at the given indices: the draw key holds keys,
  // not indices, so a re-queried board (closed topics fetched in, a topic
  // added above) redraws even when the indices match.
  function names(list) { return list.map(function (i) { return topics[i] ? keyOf(topics[i]) : ""; }).join("\u0000"); }

  function kick() {
    if (stopped || raf) return;
    if (window.wsReadPhase) { raf = -1; window.wsReadPhase(run); }
    else raf = requestAnimationFrame(run);
  }
  // A size change inside the board (a topic swapped, a body or settled list
  // opened, closed topics fetched in) can change the topic list and every
  // position; the box's own size changes when its tab shows or the window
  // resizes.
  function reflow() { panelDirty = true; dirty = true; insetDirty = true; kick(); }
  // The dashboard writes --wb-rail-inset on the host as its toolbar changes.
  // Observe only host inputs, not the offset writes below it.
  var mo = window.MutationObserver ? new window.MutationObserver(reflow) : null;
  if (mo) mo.observe(host, { attributes: true, attributeFilter: ["style", "class"] });
  function onScroll() { scrollSeen = true; kick(); }
  scroller.addEventListener("scroll", onScroll, { passive: true });
  window.addEventListener("resize", reflow);
  var boardWidth = -1;
  function onResize(entries) {
    if (entries && entries.length && host.hasAttribute && host.hasAttribute("data-board-free")) {
      var onlyBoardHeight = true;
      for (var ei = 0; ei < entries.length; ei++) {
        var et = entries[ei].target;
        var isBoard = et && (et.id === "r-board" || (et.classList && et.classList.contains("r-board")));
        if (!isBoard) { onlyBoardHeight = false; break; }
        var w = entries[ei].contentRect ? Math.round(entries[ei].contentRect.width) : -1;
        if (w >= 0 && boardWidth >= 0 && w !== boardWidth) { onlyBoardHeight = false; boardWidth = w; break; }
        if (w >= 0) boardWidth = w;
      }
      if (onlyBoardHeight) { kick(); return; }
    }
    reflow();
  }
  var ro = window.ResizeObserver ? new ResizeObserver(onResize) : null;
  // ResizeObserver delivers an initial entry for every newly observed target.
  // Keep the registration set stable so that delivery causes one reflow for
  // new geometry, not a disconnect/reobserve loop on every dirty pass.
  var observedLayoutTargets = typeof Set === "function" ? new Set() : null;
  function observeLayoutTargets() {
    if (!ro) return;
    if (!observedLayoutTargets) {
      ro.disconnect();
      ro.observe(box);
      host.querySelectorAll('.entry-panel, .tophead').forEach(function (p) { ro.observe(p); });
      Array.prototype.forEach.call(box.children, function (c) { if (!c.classList.contains("oq-wrap")) ro.observe(c); });
      return;
    }
    var next = new Set([box]);
    host.querySelectorAll('.entry-panel, .tophead').forEach(function (p) { next.add(p); });
    Array.prototype.forEach.call(box.children, function (c) { if (!c.classList.contains("oq-wrap")) next.add(c); });
    var changed = next.size !== observedLayoutTargets.size;
    if (!changed) next.forEach(function (el) { if (!observedLayoutTargets.has(el)) changed = true; });
    if (!changed) return;
    if (typeof ro.unobserve === "function") {
      observedLayoutTargets.forEach(function (target) { if (!next.has(target)) ro.unobserve(target); });
      next.forEach(function (target) { if (!observedLayoutTargets.has(target)) ro.observe(target); });
    } else {
      ro.disconnect();
      next.forEach(function (target) { ro.observe(target); });
    }
    observedLayoutTargets = next;
  }
  observeLayoutTargets();

  host.addEventListener('toggle', reflow, true);
  host.addEventListener('wbhistoryload', reflow);
  host.addEventListener('contentvisibilityautostatechange', reflow, true);
  kick();

  st.refresh = function () {
    if (stopped) return;
    if (st.host !== host || host.isConnected === false || st.sessionID !== sessionID) {
      st.off();
      return;
    }
    if (panelStuck && (panelStuck.isConnected === false || (host.contains && !host.contains(panelStuck)))) {
      clearPanel(panelStuck);
      panelStuck = null;
    }
    found = [];
    topics = [];
    panelRows = [];
    dirty = true;
    fresh = true;
    panelDirty = true;
    insetDirty = true;
    last = null;
    reflow();
  };
  st.off = function () {
    if (stopped) return;
    stopped = true;
    st.refresh = null;
    if (raf > 0) cancelAnimationFrame(raf);
    raf = 0;
    if (ro) ro.disconnect();
    if (observedLayoutTargets) observedLayoutTargets.clear();
    if (mo) mo.disconnect();
    host.removeEventListener("toggle", reflow, true);
    host.removeEventListener("wbhistoryload", reflow);
    host.removeEventListener("contentvisibilityautostatechange", reflow, true);
    st.host = null;
    st.sessionID = null;
    clearPanel(panelStuck);
    scroller.removeEventListener("scroll", onScroll);
    window.removeEventListener("resize", reflow);
    if (stuck) stuck.classList.remove("wb-stuck");
    stuck = null;
  };
  }
  if (window.wsReadPhase) window.wsReadPhase(setup); else setup();
})();
