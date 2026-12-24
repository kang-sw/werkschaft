// Viewport visibility, scroll ownership, and explicit navigation controls.
  // viewKit holds the dashboard board's visibility source and keep-in-place
  // helper. win gives the globals it uses, so the kit runs under a fake
  // window too.
  //
  // watch(node, {onChange, onOut, margin}) subscribes to node's viewport
  // visibility: one IntersectionObserver per rootMargin, all with root null,
  // so whichever ancestor scrolls (a column, the pinned column, the
  // document) clips it. A margin reaches past an inner scroller's clip
  // only as a scroll margin (a root margin widens the viewport alone), so
  // each observer takes it as both where the browser has scroll margins;
  // bands tells whether it has, that is whether a margin means the same
  // distance from the view whichever ancestor scrolls. Each call is its own
  // subscription. onChange gets every report {node, ratio, visible, rect};
  // onOut runs once per change from ratio > 0 to 0 (a first report of 0
  // has not left view). seen(node) reads the node's last report without a
  // layout. sweep() drops the subscriptions of nodes no longer on the page.
  //
  // keep(node) captures the reading-line panel on node's actual scroller.
  // Nested synchronous mutations share one transaction; the last apply()
  // resolves that identity and writes at most once. There is no ordinary
  // resize session or substituted reference. capture:false only inspects
  // exposed geometry. Owners retain native-anchor suppression and input
  // listeners; input/momentum suppress captures until 200 ms after scrolling.
  // jump(node, {block, behavior}) alone follows asynchronous layout, until
  // 150 ms / five stable frames or its non-renewing 2 s cap. It has priority
  // over ordinary transactions, and input cancels it immediately.
  function viewKit(win) {
    var doc = win.document, observers = {}, reports = new WeakMap(), sessions = new Map(), owners = new Map();
    var watchNodes = new Set(), pendingOwners = new WeakSet(), watchFrame = false;
    var watchOwner = {}, watchBatch = 0;
    var IO = win.IntersectionObserver, bands = !!(IO && IO.prototype && "scrollMargin" in IO.prototype);
    function observer(margin) {
      if (observers[margin]) return observers[margin];
      var o = observers[margin] = { subs: new Map(), io: null };
      o.io = new win.IntersectionObserver(function (entries) {
        entries.forEach(function (e) {
          var list = o.subs.get(e.target);
          if (!list) return;
          var r = { node: e.target, ratio: e.intersectionRatio, visible: e.intersectionRatio > 0, rect: e.boundingClientRect };
          // A skipped descendant has no box until its subtree renders. Retry
          // discovery once on intersection, sharing the initial watch batch.
          if ((r.visible || e.isIntersecting) && pendingOwners.has(e.target)) watch(e.target);
          var s = reports.get(e.target) || { by: {} };
          s.by[margin] = r;
          s.last = r;
          reports.set(e.target, s);
          list.slice().forEach(function (sub) {
            if (sub.gone) return;
            var was = sub.ratio;
            sub.ratio = r.ratio;
            if (sub.onChange) sub.onChange(r);
            if (!sub.gone && sub.onOut && was > 0 && r.ratio === 0) sub.onOut(r);
          });
        });
      }, bands ? { root: null, rootMargin: margin, scrollMargin: margin, threshold: [0] } : { root: null, rootMargin: margin, threshold: [0] });
      return o;
    }
    function drop(sub) {
      if (sub.gone) return;
      sub.gone = true;
      if (sub.node.wbWatch === sub.handle) {
        delete sub.node.wbWatch;
        delete sub.node.wbViewedExposure;
      }
      var o = observers[sub.margin], list = o && o.subs.get(sub.node);
      if (!list) return;
      list.splice(list.indexOf(sub), 1);
      if (!list.length) {
        o.subs.delete(sub.node); o.io.unobserve(sub.node);
        // The first ownership read may be parked while frames are paused.
        if (pendingOwners.has(sub.node) && !Object.keys(observers).some(function (m) {
          return observers[m].subs.has(sub.node);
        })) {
          watchNodes.delete(sub.node);
          pendingOwners.delete(sub.node);
        }
      }
    }
    function watch(node) {
      watchNodes.add(node);
      if (!watchFrame) {
        watchFrame = true;
        // A second read round can queue another batch before the first
        // write runs. Cancel both together when the board is reused.
        var job = { owner: watchOwner, key: 'watch-' + (++watchBatch) };
        win.wsReadPhase(function () {
          if (job.owner !== watchOwner) return;
          watchFrame = false;
          var scrollers = new Set(), snap = snapshot();
          watchNodes.forEach(function (n) {
            if (n.isConnected === false) return;
            // Passive discovery must not force layout inside auto-skipped streams.
            if (!checkRendered(n, { visibilityProperty: true, contentVisibilityAuto: true })) return;
            pendingOwners.delete(n);
            scrollers.add(snap.scroller(n));
          });
          watchNodes.clear();
          if (!scrollers.size) return;
          var initial = [], root = docScroller();
          scrollers.forEach(function (s) { initial.push({ node: s, top: s.scrollTop }); });
          // owner disables native anchoring. Do not dirty layout between this
          // snapshot and the session's later geometry readers, or between
          // owners: all their initial scroll positions were read above.
          win.wsWritePhase(function () {
            if (job.owner !== watchOwner) return;
            initial.forEach(function (s) { if (s.node.isConnected !== false) owner(s.node, s.top, s.node === root); });
          }, job);
        }, job);
      }
    }
    function subscribe(node, opt) {
      opt = opt || {};
      var sub = { node: node, margin: opt.margin || "0px", onChange: opt.onChange, onOut: opt.onOut, ratio: undefined, gone: false };
      var handle = { node: node, unwatch: function () { drop(sub); } };
      sub.handle = handle;
      if (!node || !win.IntersectionObserver) { sub.gone = true; return handle; }
      pendingOwners.add(node);
      watch(node);
      var o = observer(sub.margin), list = o.subs.get(node);
      // A node already observed reports only on a change: observing it
      // again gives the new subscription its first report.
      if (list) { list.push(sub); o.io.unobserve(node); } else o.subs.set(node, [sub]);
      o.io.observe(node);
      return handle;
    }
    function unwatch(handle) { if (handle && handle.unwatch) handle.unwatch(); }
    function sweep() {
      Object.keys(observers).forEach(function (m) {
        var gone = [];
        observers[m].subs.forEach(function (list, node) { if (!node.isConnected) gone = gone.concat(list); });
        gone.forEach(drop);
      });
      owners.forEach(function (o, scroller) {
        if (!scroller.isConnected) o.off();
      });
    }
    function dispose() {
      win.wsLayoutScheduler.cancelOwner(watchOwner);
      watchOwner = {};
      watchFrame = false;
      watchNodes.clear();
      pendingOwners = new WeakSet();
      Object.keys(observers).forEach(function (m) {
        observers[m].subs.forEach(function (list) { list.slice().forEach(drop); });
      });
      observers = {};
      reports = new WeakMap();
      // Retire jumps silently. Ending one as user input could navigate the
      // incoming session. Only the local owner may release its anchor style.
      sessions.forEach(function (s) { if (s.retire) s.retire(); });
      owners.forEach(function (o, scroller) { o.off(!!boardOwner(scroller)); });
      sessions.clear();
      releaseStickyState();
      invalidate();
    }
    function seen(node, margin) {
      var s = reports.get(node);
      return s ? (margin ? s.by[margin] || null : s.last) : null;
    }
    // A node's nearest scroller: the first ancestor whose overflow scrolls
    // and whose content overflows it, else the document's.
    function docScroller() { return doc.scrollingElement || doc.documentElement; }
    // A board body owns its scroll whether or not it overflows now: a pane body
    // (.gal-pbody), a card body (.bc-body) and a dashboard board topic section.
    // Ownership must survive a short card growing into overflow.
    function ownsBody(p) {
      return !!(p && p.classList && (p.classList.contains("gal-pbody") || p.classList.contains("bc-body") || (p.classList.contains("topic") && p.hasAttribute && p.hasAttribute("data-topic"))));
    }
    // Layout generations share ancestor styles across repeated discovery walks.
    var overflowStyles = new WeakMap(), layoutGen = 0;
    var scrollerCache = typeof WeakMap === "function" ? new WeakMap() : null;
    function invalidate() { layoutGen++; }
    function inOverviewMode() {
      return !!(doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-overview"));
    }
    function isNonScrollWrapper(p) {
      if (!p) return false;
      if (p.id === "r-board") return true;
      var cl = p.classList;
      return !!(cl && (cl.contains("r-board") || cl.contains("closed-page") || cl.contains("wb-history") || cl.contains("history-live") || cl.contains("tophead") || cl.contains("bc-in")));
    }
    function isOverviewClippedTopic(p, overview) {
      return !!(overview && p && p.classList && p.classList.contains("topic") && p.hasAttribute && p.hasAttribute("data-topic") && !p.hasAttribute("data-overview-live") && !p.hasAttribute("data-max"));
    }
    var SCROLLER_FAST = 1, SCROLLER_DOCUMENT_FLOW = 16;
    function isDocumentFlowColumn(p) {
      if (!p || p.id !== "bcol") return false;
      var host = p.parentElement, cl = host && host.classList;
      return !!(cl && cl.contains("dgrid") && cl.contains("board"));
    }
    function isFastScrollOwner(p, overview) {
      if (!p || !p.wbScrollOwner || isOverviewClippedTopic(p, overview)) return false;
      if (p.id === "bcol") return true;
      var cl = p.classList;
      if (!cl) return false;
      if (cl.contains("gal-pbody") || cl.contains("bc-body")) return true;
      return cl.contains("topic") && p.hasAttribute && p.hasAttribute("data-topic") &&
        (p.hasAttribute("data-max") || p.hasAttribute("data-overview-live"));
    }
    function scrollerAncestorState(p, overview) {
      var st = isDocumentFlowColumn(p) ? SCROLLER_DOCUMENT_FLOW : isFastScrollOwner(p, overview) ? SCROLLER_FAST : 0;
      if (p.hasAttribute) {
        if (p.hasAttribute("data-max")) st |= 2;
        if (p.hasAttribute("data-overview-live")) st |= 4;
        if (p.hasAttribute("data-docked")) st |= 8;
      }
      return st;
    }
    function overflowYOf(p) {
      var cls = p.className, sty = p.getAttribute ? p.getAttribute('style') : null;
      var cached = overflowStyles.get(p);
      if (cached && cached.gen === layoutGen && cached.cls === cls && cached.sty === sty) return cached.oy;
      var oy = win.getComputedStyle(p).overflowY;
      overflowStyles.set(p, { gen: layoutGen, cls: cls, sty: sty, oy: oy });
      return oy;
    }
    if (win.addEventListener) win.addEventListener('resize', invalidate, { passive: true });
    if (win.MutationObserver && doc.documentElement) {
      new win.MutationObserver(invalidate).observe(doc.documentElement, { attributes: true, subtree: true,
        attributeFilter: ['data-max', 'data-overview', 'data-overview-live', 'data-docked', 'data-board-free'] });
    }
    function scrollerCacheLookup(node, overview) {
      if (!scrollerCache || !node || typeof node !== "object") return null;
      var cached = scrollerCache.get(node);
      if (!cached || cached.gen !== layoutGen || cached.overview !== overview) return null;
      var p0 = node.parentElement;
      for (var i = 0; i < cached.parents.length; i++, p0 = p0 && p0.parentElement) {
        if (p0 !== cached.parents[i] || scrollerAncestorState(p0, overview) !== cached.states[i]) return null;
      }
      return cached.hitTerminal || !p0 || p0 === doc.body || p0 === doc.documentElement ? cached : null;
    }
    function scrollerOf(node) {
      var overview = inOverviewMode();
      var cached = scrollerCacheLookup(node, overview);
      if (cached) return cached.scroller;
      var parents = [], states = [], found = null, speculative = false, hitTerminal = false;
      for (var p = node && node.parentElement; p && p !== doc.body && p !== doc.documentElement; p = p.parentElement) {
        var state = scrollerAncestorState(p, overview);
        parents.push(p);
        states.push(state);
        if (state & SCROLLER_DOCUMENT_FLOW) { found = docScroller(); hitTerminal = true; break; }
        if (state & SCROLLER_FAST) { found = p; hitTerminal = true; break; }
        if (isNonScrollWrapper(p) || isOverviewClippedTopic(p, overview)) continue;
        var oy = overflowYOf(p);
        if (oy === "auto" || oy === "scroll" || oy === "overlay") {
          if (ownsBody(p) || p.scrollHeight > p.clientHeight) { found = p; hitTerminal = true; break; }
          speculative = true;
        }
      }
      if (!found) found = docScroller();
      if (scrollerCache && node && typeof node === "object" && !speculative) {
        scrollerCache.set(node, { scroller: found, parents: parents, states: states, overview: overview, gen: layoutGen, hitTerminal: hitTerminal });
      }
      return found;
    }
    function shiftY(el) {
      var t = win.getComputedStyle(el).transform, m = t && /^matrix(3d)?\((.*)\)$/.exec(t);
      if (!m) return 0;
      var v = m[2].split(",").map(parseFloat);
      return (m[1] ? v[13] : v[5]) || 0;
    }
    // layoutTop is node's top in the viewport with the transforms between
    // it and its scroller taken out; scrollerTop is the scroller's content
    // top in the viewport.
    function layoutTop(node, scroller) {
      var y = node.getBoundingClientRect().top;
      for (var p = node; p && p !== scroller; p = p.parentElement) y -= shiftY(p);
      return y;
    }
    function scrollerTop(scroller) { return scroller === docScroller() ? 0 : scroller.getBoundingClientRect().top + (scroller.clientTop || 0); }
    // Sticky heads (.tophead, .bc-hd) are indexed once per document and kept
    // current from subtree and class mutations. Captures still read visibility,
    // style and geometry fresh in document order; only membership is cached.
    var stickyKey = typeof Symbol === "function" ? Symbol.for("ws.viewKit.stickyHeads") : "__wsViewKitStickyHeads";
    var stickyHeld = null;
    function isStickyHead(node) {
      if (!node || node.nodeType === 3) return false;
      if (node.matches) return node.matches('.tophead, .bc-hd');
      var cl = node.classList;
      return !!(cl && (cl.contains('tophead') || cl.contains('bc-hd')));
    }
    function stickyState() {
      if (stickyHeld) return stickyHeld;
      var state = null;
      try { state = doc[stickyKey]; } catch (e) {}
      if (!state) {
        state = { members: new Set(), seeded: false, observer: null, fallback: false, users: 0 };
        try { doc[stickyKey] = state; } catch (e) {}
      }
      state.users++;
      stickyHeld = state;
      return state;
    }
    function releaseStickyState() {
      var state = stickyHeld;
      if (!state) return;
      stickyHeld = null;
      state.users--;
      if (state.users > 0) return;
      if (state.observer && state.observer.disconnect) state.observer.disconnect();
      state.observer = null;
      state.members.clear();
      state.seeded = false;
      state.fallback = false;
      try { if (doc[stickyKey] === state) delete doc[stickyKey]; } catch (e) {}
    }
    function stickyRemoveSubtree(state, node) {
      if (!node || node.nodeType === 3 || !state.members.size) return;
      state.members.forEach(function (head) {
        if (head === node || (node.contains && node.contains(head))) state.members.delete(head);
      });
    }
    function stickyAddSubtree(state, node) {
      if (!node || node.nodeType === 3 || node.isConnected === false) return;
      if (isStickyHead(node)) state.members.add(node);
      if (node.children && node.children.length && node.querySelectorAll) {
        var list = node.querySelectorAll('.tophead, .bc-hd');
        for (var i = 0; i < list.length; i++) if (list[i].isConnected !== false) state.members.add(list[i]);
      }
    }
    function applyStickyRecords(state, records) {
      if (!records) return;
      for (var i = 0; i < records.length; i++) {
        var record = records[i];
        if (!record) continue;
        if (record.type === 'attributes') {
          var target = record.target;
          if (!target) continue;
          if (isStickyHead(target) && target.isConnected !== false) state.members.add(target);
          else state.members.delete(target);
        } else if (record.type === 'childList') {
          var removed = record.removedNodes || [];
          for (var j = 0; j < removed.length; j++) stickyRemoveSubtree(state, removed[j]);
          var added = record.addedNodes || [];
          for (var k = 0; k < added.length; k++) stickyAddSubtree(state, added[k]);
        }
      }
    }
    function docOrder(a, b) {
      if (a === b) return 0;
      if (a.compareDocumentPosition && b.compareDocumentPosition) {
        var pos = a.compareDocumentPosition(b);
        if (pos & 2) return 1;
        if (pos & 4) return -1;
      }
      var pa = [], pb = [], x, y;
      for (x = a; x; x = x.parentElement) pa.push(x);
      for (y = b; y; y = y.parentElement) pb.push(y);
      var ia = pa.length - 1, ib = pb.length - 1;
      while (ia >= 0 && ib >= 0 && pa[ia] === pb[ib]) { ia--; ib--; }
      if (ia < 0) return -1;
      if (ib < 0) return 1;
      var parent = pa[ia].parentElement;
      if (parent && parent.children) {
        var ai = Array.prototype.indexOf.call(parent.children, pa[ia]);
        var bi = Array.prototype.indexOf.call(parent.children, pb[ib]);
        if (ai >= 0 && bi >= 0 && ai !== bi) return ai - bi;
      }
      return 0;
    }
    function stickyHeadsFor(scroller, main) {
      var state = stickyState();
      if (!state.seeded) {
        state.seeded = true;
        if (win.MutationObserver && doc.documentElement) {
          state.observer = new win.MutationObserver(function (records) { applyStickyRecords(state, records); });
          state.observer.observe(doc.documentElement, { childList: true, subtree: true, attributes: true, attributeFilter: ['class'] });
        } else {
          state.fallback = true;
        }
        var initial = doc.querySelectorAll('.tophead, .bc-hd');
        for (var i = 0; i < initial.length; i++) if (initial[i].isConnected !== false) state.members.add(initial[i]);
      }
      if (state.fallback) return Array.from((main ? doc : scroller).querySelectorAll('.tophead, .bc-hd'));
      if (state.observer && state.observer.takeRecords) {
        var pending = state.observer.takeRecords();
        if (pending && pending.length) applyStickyRecords(state, pending);
      }
      var docRoot = doc.documentElement;
      state.members.forEach(function (head) {
        if (head.isConnected === false || (docRoot && docRoot.contains && !docRoot.contains(head))) state.members.delete(head);
      });
      var list = [];
      state.members.forEach(function (head) {
        if (head.isConnected === false) return;
        if (main) {
          if (docRoot && docRoot.contains && !docRoot.contains(head)) return;
        } else if (head === scroller || !(scroller.contains && scroller.contains(head))) {
          return;
        }
        list.push(head);
      });
      list.sort(docOrder);
      return list;
    }
    // bare leaves out the sticky heads: their rects move with the scroll
    // position, so a destination measured against them is too.
    function viewport(scroller, read, bare) {
      read = read || function (n) { return n.getBoundingClientRect(); };
      var main = scroller === docScroller(), r = main ? { top: 0, bottom: win.innerHeight || scroller.clientHeight } : read(scroller);
      var top = Math.max(0, r.top + (main ? 0 : scroller.clientTop || 0));
      var bottom = Math.min(win.innerHeight || scroller.clientHeight, main ? r.bottom : r.top + (scroller.clientTop || 0) + scroller.clientHeight);
      var style = win.getComputedStyle(scroller);
      top += parseFloat(style.scrollPaddingTop) || 0;
      // The rail publishes its clearance on sticky heads, not on the host.
      if (!bare) stickyHeadsFor(scroller, main).filter(rendered).forEach(function (head) {
        var hs = win.getComputedStyle(head), h = read(head);
        if (hs.position === 'sticky' && h.height && h.top <= top + (parseFloat(hs.top) || 0) + 1 && h.bottom > top)
          top = Math.max(top, h.bottom);
      });
      return { top: top, bottom: bottom, left: main ? 0 : Math.max(0, r.left + (scroller.clientLeft || 0)),
        right: Math.min(win.innerWidth || r.right || Infinity, main ? win.innerWidth || Infinity : r.left + (scroller.clientLeft || 0) + scroller.clientWidth) };
    }
    // A geometry read inside closed details can itself force a display-lock
    // update and full-document layout. Reject hidden ancestry BEFORE any rect,
    // client box or scroller inspection; the details' own summary still shows.
    function rendered(node) { return checkRendered(node, { visibilityProperty: true }); }
    function checkRendered(node, options) {
      if (!node || node.isConnected === false) return false;
      var overview = inOverviewMode();
      for (var p = node, branch = node; p; branch = p, p = p.parentElement) {
        if (p.hidden) return false;
        if (p.hasAttribute) {
          if (p.hasAttribute("data-state-filtered")) return false;
          if (!overview && !p.hasAttribute("data-max")) {
            var off = p.getAttribute("data-wb-offwindow");
            if (off === "hidden" || off === "parked") return false;
          }
        }
        if (p !== node && p.tagName === 'DETAILS' && !p.open) {
          var summary = Array.from(p.children || []).find(function (n) { return n.tagName === 'SUMMARY'; });
          if (branch !== summary) return false;
        }
      }
      if (node.checkVisibility) return node.checkVisibility(options);
      // Older engines lack checkVisibility. Style reads do not open a hidden
      // details subtree's forced geometry scope (already rejected above).
      for (var p = node; p; p = p.parentElement) {
        var s = win.getComputedStyle(p);
        if (s.display === 'none' || (p === node && (s.visibility === 'hidden' || s.visibility === 'collapse')) || s.contentVisibility === 'hidden') return false;
      }
      return true;
    }
    function exposed(node, scroller, view, read) {
      if (!rendered(node)) return false;
      read = read || function (n) { return n.getBoundingClientRect(); };
      var v = view || viewport(scroller, read), r = read(node), top = Math.max(v.top, r.top), bottom = Math.min(v.bottom, r.bottom);
      var left = Math.max(v.left, r.left), right = Math.min(v.right, r.right);
      if (!(r.height > 0 && bottom - top >= 1 && right - left >= 1)) return false;
      for (var p = node.parentElement; p && p !== scroller && p !== doc.body; p = p.parentElement) {
        if (/hidden|clip|auto|scroll/.test(win.getComputedStyle(p).overflowY)) {
          var box = read(p); top = Math.max(top, box.top); bottom = Math.min(bottom, box.bottom);
          left = Math.max(left, box.left); right = Math.min(right, box.right);
        }
      }
      return r.height > 0 && bottom - top >= 1 && right - left >= 1;
    }
    // reading(scroller, scope) picks only among scope and its descendants.
    function reading(scroller, scope) {
      if (doc && (doc.hidden || (doc.documentElement && doc.documentElement.hasAttribute && doc.documentElement.hasAttribute("data-animation-paused")))) return null;
      // One synchronous capture has one viewport. Re-scanning every sticky
      // head for every candidate makes history initialization/resize cubic
      // in board size; reject offscreen boxes before walking their ancestry.
      var root = scroller === docScroller() ? doc : scroller, view = viewport(scroller), line = view.top + 1;
      var selector = '.entry-panel, .wb-entry:not(.panel), .doc-frame, [data-card]', rects = new Map();
      function read(n) { if (!rects.has(n)) rects.set(n, n.getBoundingClientRect()); return rects.get(n); }
      function eligible(n) {
        if ((scope && !scope.contains(n)) || !rendered(n) || (n.matches('.doc-frame') && n.closest('.entry-panel'))) return false;
        return exposed(n, scroller, view, read) && scrollerOf(n) === scroller;
      }
      // Frame-height batches normally capture the unit under the reading line
      // in constant work, rather than enumerating the entire long board.
      if (doc.elementFromPoint) {
        var hit = doc.elementFromPoint((view.left + view.right) / 2, line), path = [];
        for (var p = hit; p && p !== root; p = p.parentElement) {
          if (p.matches && p.matches(selector) && eligible(p)) path.push(p);
        }
        path.sort(function (a, b) { return read(a).top - read(b).top; });
        var atLine = path.find(function (n) { var r = read(n); return r.top <= line && r.bottom > line; });
        if (atLine) return atLine;
      }
      // Gaps, overlays and old engines retain the exact previous selection
      // rule, but hidden history/system runs are never measured and each
      // candidate rect is read once, including sorting/line selection.
      var nodes = Array.from((scope || root).querySelectorAll(selector)).concat(scope && scope.matches(selector) ? [scope] : []).filter(rendered).filter(eligible);
      nodes.sort(function (a, b) { return read(a).top - read(b).top; });
      return nodes.find(function (n) { var r = read(n); return r.top <= line && r.bottom > line; }) ||
        nodes.find(function (n) { return read(n).top > line; }) || null;
    }
