// The board binding can outlive a rail. Keep it outside the session closure.
;(function (bindBoard) {
  if (!bindBoard || bindBoard.wbRailBound || !document.getElementById("bcol")) return;
  window.wbBindBoard = function (node) {
    bindBoard(node);
    if (window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
  };
  window.wbBindBoard.wbRailBound = true;
})(window.wbBindBoard);

;(function (inactive) {
  // Topic rail. The topic being read keeps its head (.tophead: its title bar,
  // note, and summary line) stuck at the top of the board's scroll area
  // (position: sticky, under .wb-rail). A host can rail other board nodes
  // beside the topics (items, below). The dashboard re-runs this after every
  // board swap (wbForm), so it tears down what the previous run attached.
  // The rail also publishes the offsets the open-question pill clears
  // (offsets, below).
  var d = document;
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
  if (st.host && (st.host !== host || st.sessionID !== sessionID)) {
    if (st.off) st.off();
  } else if (st.host === host && st.sessionID === sessionID && st.refresh) {
    st.refresh();
    return;
  } else if (st.off) st.off();
  st.host = host;
  st.sessionID = sessionID;
  var job = { owner: {}, key: "sticky-rail" }, stopped = false, revision = 0;
  var root = null, scroller = null, padTop = 0;

  // inset is the room the host keeps at the top of its scroll area for a
  // sticky row of its own (--wb-rail-inset on the host, in px; the
  // dashboard's board header row): the current head sticks below it. Cache it
  // between size/input changes; the host can publish it after the rail has
  // started.
  var topics = [], found = [], dirty = true, fresh = false, last = "", stuck = null, inset = 0, insetDirty = true;
  function readInset() {
    if (!insetDirty) return;
    var cs = globalThis.getComputedStyle(host);
    // The dashboard column scrolls locally. Board-first and full pages scroll the window.
    if (!scroller) root = /auto|scroll/.test(cs.overflowY) ? box : null;
    inset = parseFloat(cs.getPropertyValue("--wb-rail-inset")) || 0;
    padTop = root ? parseFloat(cs.paddingTop) || 0 : 0;
    insetDirty = false;
  }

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
  // A panel's tools share its head button's row, so they stick and compact
  // with it.
  var OPEN_PANELS = 'div.entry-panel[data-open]:not([data-max]):not(.msg)';
  function headOf(p) { return p.querySelector(':scope > .entry-panel-head'); }
  function toolsOf(p) { return p.querySelector(':scope > .entry-panel-tools'); }
  function panelOpen(p) { return p.hasAttribute('data-open'); }
  // A pair lives for one frame. Reconcile it against the live inventory so
  // refreshes can reuse matching probes and discard changed or removed heads.
  var probing = new Map();
  function rowH(probe) { return probe.getBoundingClientRect().height; }
  function readPanels(scroll, origin) {
    var pending = [], rows = [];
    Array.prototype.forEach.call(host.querySelectorAll(OPEN_PANELS), function (p) {
      if (p.hasAttribute('data-wb-rail-probe') || p.isConnected === false) return;
      var sum = headOf(p), tools = toolsOf(p);
      if (!sum || (p.checkVisibility && !p.checkVisibility({ contentVisibilityAuto: true }))) return;
      var r = p.getBoundingClientRect(), a = p.parentElement.getBoundingClientRect();
      var topic = p.closest('section.topic'), head = topic && topic.querySelector(':scope > .tophead');
      var classes = sum.className.split(/\s+/).filter(function (c) { return c && c !== 'wb-panel-stuck'; });
      var context = ['wb-paired-b', 'historical'].filter(function (c) { return p.parentElement.classList.contains(c); }).join(' ');
      var key = context + '\n' + sum.innerHTML + '\n' + p.className + '\n' + classes.join(' ') + (tools ? '\n' + tools.innerHTML : '');
      var sizes = panelSizeCache.get(p), pair = probing.get(p);
      if (!sizes || sizes.width !== r.width || sizes.key !== key) {
        if (pair && pair.width === r.width && pair.key === key &&
            pair.stage.parentElement === host && pair.rest.parentElement === pair.stage && pair.compact.parentElement === pair.stage) {
          var resting = rowH(pair.rest), compact = rowH(pair.compact);
          sizes = { width: r.width, key: key, comp: Math.max(0, resting - compact), compact: compact };
          panelSizeCache.set(p, sizes);
        } else {
          pending.push({ panel: p, sum: sum, tools: tools, width: r.width, key: key, context: context });
        }
      }
      // Retain the last measured heights during replacement, including the
      // panel's contribution to pill clearance, at the current scroll position.
      if (sizes && r.bottom > a.top) rows.push({ panel: p, sum: sum, tools: tools,
        start: a.top - origin + scroll, end: r.bottom - origin + scroll,
        headH: head ? head.offsetHeight : 0, comp: sizes.comp, compact: sizes.compact });
    });
    rows.sort(function (a, b) { return (a.start - a.headH) - (b.start - b.headH); });
    return { pending: pending, rows: rows };
  }
  function makeProbe(item, stage, compact) {
    var probe = item.panel.cloneNode(false), copy = item.sum.cloneNode(true);
    probe.removeAttribute('id');
    probe.removeAttribute('name');
    probe.removeAttribute('data-key');
    probe.setAttribute('data-wb-rail-probe', '');
    probe.inert = true;
    probe.style.cssText = 'position:absolute;top:0;left:0;visibility:hidden;pointer-events:none;box-sizing:border-box;margin:0;width:' + item.width + 'px';
    copy.classList.toggle('wb-panel-stuck', compact);
    probe.appendChild(copy);
    if (item.tools) probe.appendChild(item.tools.cloneNode(true));
    probe.querySelectorAll('[id], [data-key], [data-bpc-key], [data-bpc-trigger]').forEach(function (el) {
      el.removeAttribute('id');
      el.removeAttribute('data-key');
      el.removeAttribute('data-bpc-key');
      el.removeAttribute('data-bpc-trigger');
    });
    stage.appendChild(probe);
    return probe;
  }
  function clearProbes() {
    probing.forEach(function (pair) { pair.stage.remove(); });
    probing.clear();
  }
  function finishPanels(pass) {
    clearProbes();
    panelRows = pass.rows;
    // Register only real panels, before appending the next temporary pairs.
    observeLayoutTargets();
    pass.pending.forEach(function (item) {
      if (!item.panel.isConnected || !host.contains(item.panel) || !panelOpen(item.panel) ||
          item.sum.parentElement !== item.panel) return;
      // Keep copies outside the topics that cards decorate and history serializes.
      // Reproduce only the parent selectors that affect header geometry.
      var stage = d.createElement('div');
      stage.className = item.context;
      stage.inert = true;
      stage.style.cssText = 'position:fixed;top:0;left:0;width:0;height:0;contain:strict;visibility:hidden;overflow-wrap:anywhere';
      host.appendChild(stage);
      probing.set(item.panel, { width: item.width, key: item.key, stage: stage,
        rest: makeProbe(item, stage, false), compact: makeProbe(item, stage, true) });
    });
  }
  function clearPanel(sum) {
    if (!sum) return;
    sum.classList.remove('wb-panel-stuck');
    if (sum.parentElement) sum.parentElement.style.removeProperty('--wb-stuck-comp');
  }
  function drawPanels(line, publishOffsets) {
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
      if (candidate.start + candidate.comp > line + candidate.headH ||
          candidate.end <= candidate.start + candidate.comp + candidate.compact ||
          candidate.end <= line + candidate.headH) continue;
      if (candidate.sum.parentElement === candidate.panel && host.contains(candidate.panel) &&
          !candidate.panel.hasAttribute('data-max') && panelOpen(candidate.panel)) {
        row = candidate; next = row.sum; break;
      }
    }
    panelHeadH = row ? row.compact : 0;
    if (publishOffsets) panelRows.forEach(function (r) {
      put(r.sum, '--wb-rail-top', inset + 'px');
      put(r.sum, '--wb-topic-head-h', r.headH + 'px');
      if (r.tools) {
        put(r.tools, '--wb-rail-top', inset + 'px');
        put(r.tools, '--wb-topic-head-h', r.headH + 'px');
      }
    });
    if (panelStuck !== next) {
      clearPanel(panelStuck);
      if (next) next.classList.add('wb-panel-stuck');
      panelStuck = next;
    }
    if (next) {
      var style = next.parentElement.style, comp = row.comp + 'px';
      if (style.getPropertyValue('--wb-stuck-comp') !== comp) style.setProperty('--wb-stuck-comp', comp);
    }
  }
  var freeWinKey = "", freeWinChanged = false;
  function run() {
    if (stopped) return;
    if (host.isConnected === false) { window.wsWritePhase(off, job); return; }
    var stamp = revision, scrollFrame = scrollSeen;
    scrollSeen = false;
    readInset();
    var scroll = root ? root.scrollTop : window.scrollY;
    var origin = root ? root.getBoundingClientRect().top : 0;
    var deferred = !probing.size && panelDirty && scrollFrame && deferredFrames < DEFER_FRAMES;
    var pass = null;
    if (deferred) deferredFrames++;
    else if (panelDirty || probing.size) {
      deferredFrames = 0;
      pass = readPanels(scroll, origin);
    }
    var line = scroll + padTop + inset, state = readTopics(origin + padTop + inset);
    window.wsWritePhase(function () {
      if (stopped) return;
      if (host.isConnected === false) { off(); return; }
      if (revision !== stamp) return;
      if (!scroller) install();
      if (pass) {
        panelDirty = false;
        finishPanels(pass);
      } else if (deferred) {
        pruneDisconnectedTargets();
      }
      drawPanels(line, !!pass);
      publish(state);
      // Reads requested here run in the next frame, after the probe write.
      if (panelDirty || probing.size) kick();
    }, job);
  }
  function readTopics(vt) {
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
      var fi = -1;
      for (var fk = 0; fk < wn && winRects[fk].top <= vt + 1; fk++) fi = fk;
      var curLocal = fi >= 0 && winRects[fi].bottom > vt + 1 ? fi : -1;
      var fcur = curLocal >= 0 ? winRailIdx[curLocal] : -1;
      var fabove = fcur >= 0 ? fcur : (fi >= 0 ? winRailIdx[fi] + 1 : offBefore);
      var fbar = curLocal >= 0 ? stickOf(winTopics[curLocal]) : null;
      var fbarOff = 0;
      if (!fbar && fabove === 0 && winRects[0].top > vt + 1) {
        var fcap0 = winTopics[0].getAttribute && winTopics[0].getAttribute("data-anchor-cap");
        if (fcap0 !== "rail0" && (fcap0 === "0" || winRects[0].top <= vt + 16)) {
          fbar = stickOf(winTopics[0]);
          fbarOff = Math.max(0, Math.round(winRects[0].top - vt));
        }
      }
      return {
        cur: fcur,
        bar: fbar,
        barH: fbar ? fbar.offsetHeight : 0,
        barOff: fbarOff,
        stuck: curLocal >= 0 && winRects[curLocal].top < vt - 0.5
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
    if (!stopped) window.wsReadPhase(run, job);
  }
  function reflow(event) {
    if (stopped) return;
    // A toggle from a measurement copy is not a layout change.
    if (event && event.target && event.target.closest && event.target.closest('[data-wb-rail-probe]')) return;
    revision++;
    panelDirty = true; dirty = true; insetDirty = true;
    kick();
  }
  function onScroll() { scrollSeen = true; kick(); }
  var mo = null, ro = null;
  function install() {
    host.classList.add("wb-rail");
    scroller = root || window;
    scroller.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("resize", reflow);
    host.addEventListener("toggle", reflow, true);
    host.addEventListener("wbhistoryload", reflow);
    host.addEventListener("contentvisibilityautostatechange", reflow, true);
    // Only the host publishes inset changes. Descendant offsets are outputs.
    if (window.MutationObserver) {
      mo = new window.MutationObserver(reflow);
      mo.observe(host, { attributes: true, attributeFilter: ["style", "class"] });
    }
    if (window.ResizeObserver) ro = new ResizeObserver(onResize);
  }
  var lastSize = typeof WeakMap === "function" ? new WeakMap() : null;
  function entrySize(e) {
    var b = e && e.borderBoxSize && e.borderBoxSize[0];
    var r = e && e.contentRect;
    var rw = b && typeof b.inlineSize === "number" ? b.inlineSize : (r && typeof r.width === "number" ? r.width : NaN);
    var rh = b && typeof b.blockSize === "number" ? b.blockSize : (r && typeof r.height === "number" ? r.height : NaN);
    if (isNaN(rw) && isNaN(rh)) return null;
    return { w: isNaN(rw) ? -1 : Math.round(rw), h: isNaN(rh) ? -1 : Math.round(rh) };
  }
  function onResize(entries) {
    if (stopped) return;
    if (!entries || !entries.length) { reflow(); return; }
    var anyChanged = false, needReflow = false;
    for (var ei = 0; ei < entries.length; ei++) {
      var entry = entries[ei], et = entry && entry.target;
      if (et && targetDetached(et)) {
        if (ro && typeof ro.unobserve === "function") try { ro.unobserve(et); } catch (e) {}
        observedLayoutTargets.delete(et);
        continue;
      }
      var sz = entrySize(entry);
      if (!et || !sz) { anyChanged = true; needReflow = true; continue; }
      var prev = lastSize ? lastSize.get(et) : null;
      if (prev && Math.abs(sz.w - prev.w) < 1 && Math.abs(sz.h - prev.h) < 1) continue;
      if (lastSize) lastSize.set(et, sz);
      anyChanged = true;
      var isBoard = et.id === "r-board" || (et.classList && et.classList.contains("r-board"));
      if (isBoard) {
        if (prev && sz.w >= 0 && prev.w >= 0 && Math.abs(sz.w - prev.w) >= 1) needReflow = true;
      } else {
        needReflow = true;
      }
    }
    if (!anyChanged) return;
    var onlyBoardHeight = !needReflow;
    if (onlyBoardHeight) { kick(); return; }
    reflow();
  }
  // ResizeObserver delivers an initial entry for every newly observed target.
  // Keep the registration set stable so that delivery causes one reflow for
  // new geometry, not a disconnect/reobserve loop on every dirty pass.
  var observedLayoutTargets = new Set();
  function targetDetached(el) {
    return !el || el.isConnected === false || (host && typeof host.contains === "function" && !host.contains(el));
  }
  function pruneDisconnectedTargets() {
    if (ro && observedLayoutTargets.size) {
      observedLayoutTargets.forEach(function (target) {
        if (targetDetached(target)) {
          if (typeof ro.unobserve === "function") try { ro.unobserve(target); } catch (e) {}
          observedLayoutTargets.delete(target);
        }
      });
    }
    if (panelRows.length) {
      var hasDetached = false;
      for (var pi = 0; pi < panelRows.length; pi++) {
        if (!panelRows[pi] || !panelRows[pi].panel || targetDetached(panelRows[pi].panel)) {
          hasDetached = true;
          break;
        }
      }
      if (hasDetached) {
        panelRows = panelRows.filter(function (r) {
          return r && r.panel && !targetDetached(r.panel);
        });
      }
    }
    if (panelStuck && targetDetached(panelStuck)) {
      clearPanel(panelStuck);
      panelStuck = null;
    }
  }
  function observeLayoutTargets() {
    if (!ro) return;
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
  st.prune = pruneDisconnectedTargets;
  st.refresh = function () {
    if (stopped) return;
    if (st.host !== host || host.isConnected === false || st.sessionID !== sessionID) {
      off();
      return;
    }
    // Keep the last panel intervals usable by scrolls during deferral.
    fresh = true;
    last = null;
    reflow();
  };
  function off() {
    if (stopped) return;
    stopped = true;
    window.wsLayoutScheduler.cancelOwner(job.owner);
    clearProbes();
    if (ro) ro.disconnect();
    observedLayoutTargets.clear();
    if (typeof WeakMap === "function") lastSize = new WeakMap();
    if (mo) mo.disconnect();
    if (scroller) {
      host.removeEventListener("toggle", reflow, true);
      host.removeEventListener("wbhistoryload", reflow);
      host.removeEventListener("contentvisibilityautostatechange", reflow, true);
      scroller.removeEventListener("scroll", onScroll);
      window.removeEventListener("resize", reflow);
    }
    // Keep off callable without rooting this installation through window.
    st.off = inactive;
    st.prune = null;
    st.refresh = null;
    st.host = null;
    st.sessionID = null;
    clearPanel(panelStuck);
    if (stuck) stuck.classList.remove("wb-stuck");
    stuck = panelStuck = null;
    panelRows.length = 0;
    // A free-canvas rail borrows its topic list from the board.
    topics = found = null;
    ro = mo = root = scroller = host = box = null;
  }
  st.off = off;
  kick();
})(function () {});
