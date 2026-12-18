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
    function boardOwner(scroller) {
      var b = win.WsBoardScroll;
      return b && b.owns(scroller) ? b : null;
    }
    function owner(scroller, initialTop, initialMain) {
      var b = boardOwner(scroller);
      if (b) {
        var previous = owners.get(scroller);
        if (previous && previous.adopt) previous.adopt();
        return b;
      }
      var o = owners.get(scroller);
      if (o) return o;
      var main = initialMain === undefined ? scroller === docScroller() : initialMain, target = main ? win : scroller;
      o = { state: 'idle', until: 0, wrote: typeof initialTop === 'number' ? initialTop : scroller.scrollTop, transaction: null };
      owners.set(scroller, o);
      scroller.wbViewOwner = o;
      scroller.wbScrollOwner = true;
      var anchorStyle = (main ? doc.documentElement : scroller).style, oldAnchor = anchorStyle.overflowAnchor;
      anchorStyle.overflowAnchor = 'none';
      function clock() { return win.performance ? win.performance.now() : Date.now(); }
      function intent() {
        if (o.dead) return;
        o.state = 'user-scrolling'; o.until = clock() + 200;
        if (o.transaction) o.transaction.cancel();
        if (o.pin) o.pin.end();
        var s = sessions.get(scroller);
        if (s && s.follow) { scroller.scrollTo({ top: scroller.scrollTop, left: scroller.scrollLeft, behavior: 'instant' }); s.cancel(); }
      }
      ['wheel', 'touchstart', 'touchmove', 'pointerdown'].forEach(function (type) { target.addEventListener(type, intent, { passive: true, capture: true }); });
      function keyIntent(e) {
        if (!main && e.target && !scroller.contains(e.target) && doc.activeElement && !scroller.contains(doc.activeElement)) return;
        if (/^(ArrowUp|ArrowDown|ArrowLeft|ArrowRight|PageUp|PageDown|Home|End| |Spacebar)$/.test(e.key)) intent();
      }
      win.addEventListener('keydown', keyIntent, true);
      function scrolled() {
        if (o.dead) return;
        var s = sessions.get(scroller);
        if (s && s.follow) return; // Native initial smooth navigation is not input.
        var now = clock();
        if (o.state === 'user-scrolling' && !o.transaction && !o.pin && now < o.until) { o.until = now + 200; return; }
        var top = scroller.scrollTop;
        if (Math.abs(top - o.wrote) <= 1) return;
        intent();
        o.wrote = top;
      }
      target.addEventListener('scroll', scrolled, { passive: true });
      // Card/topic bodies are transient scrollers. Retiring their viewport
      // subscriptions must also release the window handler that retains them.
      o.off = function (adopting) {
        if (o.dead) return;
        o.dead = true;
        owners.delete(scroller);
        var s = sessions.get(scroller);
        if (s) { if (adopting && s.retire) s.retire(); else if (s.cancel) s.cancel(); }
        if (o.transaction) o.transaction.cancel();
        if (o.pin) o.pin.end();
        ['wheel', 'touchstart', 'touchmove', 'pointerdown'].forEach(function (type) { target.removeEventListener(type, intent, true); });
        target.removeEventListener('scroll', scrolled);
        win.removeEventListener('keydown', keyIntent, true);
        if (scroller.wbViewOwner === o) delete scroller.wbViewOwner;
        if (!adopting) {
          delete scroller.wbScrollOwner;
          anchorStyle.overflowAnchor = oldAnchor;
        }
      };
      o.adopt = function () {
        var s = sessions.get(scroller);
        if (s && s.follow && boardOwner(scroller)) boardOwner(scroller).adoptCancel();
        o.off(true);
      };
      o.ready = function () {
        if (o.dead) return false;
        if (o.state === 'user-scrolling' && clock() >= o.until) o.state = 'idle';
        return o.state === 'idle';
      };
      return o;
    }
    // pin(ref) holds ref's place in its scroller for a settle window: apply()
    // scrolls by however far ref moved since the call, and a ResizeObserver
    // re-applies it before paint while late content (images, panel frames)
    // sizes. The window ends at its non-renewing cap, on owner input, or when
    // a jump takes the scroller; after that apply() is a no-op and ordinary
    // keep() transactions own the scroller again. Writes go through the scroll
    // owner so they are not taken for user input. The board's center anchor
    // already holds every change to its own scroller, so a pin there is inert.
    var pins = new Set(), PIN_MS = 1500;
    // settleWrite reads where a scroll by delta lands (clamped to the
    // scroller's range) and returns the write that puts it there, recording
    // it as the owner's own write without reading geometry back.
    function settleWrite(o, scroller, delta) {
      var from = scroller.scrollTop, to = from;
      if (Math.abs(delta) >= 0.5) to = Math.max(0, Math.min(from + delta, Math.max(from, scroller.scrollHeight - scroller.clientHeight)));
      return function () {
        if (o.dead) return;
        if (to !== from) scroller.scrollTop = to;
        o.wrote = to;
      };
    }
    function pin(ref) {
      var scroller = scrollerOf(ref);
      if (boardOwner(scroller)) return { done: true, apply: function () {}, measure: function () { return null; }, end: function () {} };
      var o = owner(scroller), top = layoutTop(ref, scroller) - scrollerTop(scroller);
      if (o.pin) o.pin.end();
      var p = { done: false, ro: null, cap: 0 };
      p.apply = function () {
        if (p.done) return;
        if (!ref.isConnected) { p.end(); return; }
        var delta = layoutTop(ref, scroller) - scrollerTop(scroller) - top;
        if (Math.abs(delta) >= 0.5) scroller.scrollTop += delta;
        o.wrote = scroller.scrollTop;
      };
      // measure() is apply() split for a layout scheduler: it only reads, in
      // a read phase, and returns the scroll write for a later write phase
      // (null when the window is over or nothing is owed).
      p.measure = function () {
        if (p.done) return null;
        if (!ref.isConnected) { p.end(); return null; }
        return settleWrite(o, scroller, layoutTop(ref, scroller) - scrollerTop(scroller) - top);
      };
      p.end = function () {
        if (p.done) return;
        p.done = true; pins.delete(p);
        if (o.pin === p) o.pin = null;
        if (p.ro) p.ro.disconnect();
        win.clearTimeout(p.cap);
      };
      o.pin = p; pins.add(p);
      p.cap = win.setTimeout(p.end, PIN_MS);
      if (win.ResizeObserver) {
        p.ro = new win.ResizeObserver(p.apply);
        var content = scroller === docScroller() ? [doc.body] : Array.prototype.slice.call(scroller.children);
        content.concat([ref.parentElement]).forEach(function (el) { if (el) p.ro.observe(el); });
      }
      return p;
    }
    function pinning() { return pins.size; }
    // idle(scroller): no owner input in the last 200 ms, no jump following
    // and no pin holding the scroller, so a keep() transaction would write
    // without cutting a settle window short.
    function idle(scroller) { var o = owner(scroller); return o.ready() && !sessions.get(scroller) && (!!boardOwner(scroller) || !o.pin); }
    function keep(node, opt) {
      opt = opt || {};
      var scroller = opt.scroller || scrollerOf(node), o = owner(scroller), s = sessions.get(scroller);
      var inspect = { scroller: scroller, visible: function (n) { return exposed(n, scroller); }, viewport: function () { return viewport(scroller); }, apply: function () {}, measure: function () { return null; }, end: function () {} };
      // The board's keep is one center-anchor batch: apply() or end() closes it.
      if (boardOwner(scroller)) return boardOwner(scroller).keep(node, opt, inspect);
      if (opt.capture === false) return inspect;
      // The free canvas lays every card out from the anchor card's own place,
      // so only a unit inside the anchor card (scope) keeps the reader's
      // place: another card's unit moves with each relayout, and following it
      // would throw the scroll by however far a half-built card moved it.
      var free = false, scope = null;
      if (scroller && scroller.hasAttribute && scroller.hasAttribute('data-board-free') &&
          win.WsBoardAnchor && win.WsBoardAnchor.windowInfo) {
        var wi = win.WsBoardAnchor.windowInfo();
        if (wi && wi.active) {
          var ownerCard = node && node !== scroller && (win.WsBoardAnchor.owner ? win.WsBoardAnchor.owner(node) : (node.closest && node.closest('section.topic[data-topic], .bcard[data-card]')));
          if (ownerCard) {
            var cardIdx = wi.indexOf(ownerCard);
            if (cardIdx >= 0 && cardIdx !== wi.anchorIdx) return inspect;
          }
          free = true; scope = wi.list && wi.list[wi.anchorIdx] || null;
        }
      }
      if (s && s.follow) return s.handle;
      if (!o.ready()) return inspect;
      var t = o.transaction;
      if (!t) {
        var ref = typeof opt.offset === 'number' ? node : !free ? reading(scroller) : scope && reading(scroller, scope);
        var id = ref && ref.id, topic = ref && ref.closest('.topic'), name = topic && topic.getAttribute('data-topic');
        var key = ref && ref.getAttribute('data-doc-key');
        var offset = ref && (typeof opt.offset === 'number' ? opt.offset : layoutTop(ref, scroller) - scrollerTop(scroller));
        t = o.transaction = { depth: 0, done: false };
        t.cancel = function () { t.done = true; o.transaction = null; sessions.delete(scroller); };
        // measure() closes the transaction reading only and returns its
        // scroll write; apply() runs both at once.
        t.apply = function () { var write = t.measure(); if (write) write(); };
        t.measure = function () {
          if (t.done || --t.depth > 0) return null;
          t.cancel();
          if (!o.ready() || !ref) return null;
          if (!ref.isConnected) {
            ref = id ? doc.getElementById(id) : null;
            if (!ref && key) ref = Array.from(doc.querySelectorAll('.doc-frame[data-doc-key]')).find(function (n) {
              var p = n.closest('.topic'); return n.getAttribute('data-doc-key') === key && p && p.getAttribute('data-topic') === name;
            });
          }
          if (!ref || !ref.isConnected || scrollerOf(ref) !== scroller || (name && (!ref.closest('.topic') || ref.closest('.topic').getAttribute('data-topic') !== name))) return null;
          var write = settleWrite(o, scroller, layoutTop(ref, scroller) - scrollerTop(scroller) - offset);
          return function () { write(); if (!o.dead && opt.onEnd) opt.onEnd('settled'); };
        };
        sessions.set(scroller, { handle: inspect });
      }
      t.depth++;
      var used = false;
      inspect.apply = function () { if (!used) { used = true; t.apply(); } };
      inspect.measure = function () { if (used) return null; used = true; return t.measure(); };
      inspect.end = function () { if (!used) { used = true; if (!t.done && --t.depth === 0) t.cancel(); } };
      return inspect;
    }
    // Explicit Overview placement uses the navigation owner, including its
    // late-layout follow and input cancellation, never an ordinary capture.
    // readingOffset follows the sticky reading line as a reloaded board mounts;
    // ordinary offset stays relative to the scroller. Both use the same jump.
    function place(node, opt) {
      return jump(node, { offset: opt && typeof opt.offset === 'number' ? opt.offset : 0,
        readingOffset: opt && opt.readingOffset, behavior: 'instant' });
    }
    function centeredTop(scroller, r, clip, clearance, alignTop) {
      var view = viewport(scroller, function () { return clip; }, true);
      var edge = clip ? clip.top + (scroller.clientTop || 0) : 0;
      var top = Math.max(view.top, edge + clearance);
      var height = Math.max(0, view.bottom - top);
      var desired = alignTop || r.height > height ? top : top + (height - r.height) / 2;
      return Math.max(0, Math.min(scroller.scrollHeight - scroller.clientHeight, scroller.scrollTop + r.top - desired));
    }
    function jump(node, opt) {
      var scroller = opt && opt.scroller || scrollerOf(node), s = sessions.get(scroller);
      var anchor = win.WsBoardAnchor;
      if (opt && opt.centerVisible && scroller.id === 'bcol' && anchor && anchor.land && anchor.free()) {
        var clearance = typeof opt.clearance === 'function' ? opt.clearance() : opt.clearance || 0;
        var r = node.getBoundingClientRect(), clip = scroller.getBoundingClientRect();
        var offset = r.top - clip.top - (scroller.clientTop || 0);
        var recheck = typeof opt.clearance === 'function' ? function () {
          var destination = opt.clearance();
          if (Math.abs(destination - clearance) >= 0.5) {
            return centeredTop(scroller, node.getBoundingClientRect(), scroller.getBoundingClientRect(), destination, opt.alignTop);
          }
        } : null;
        if (anchor.land(node, centeredTop(scroller, r, clip, clearance, opt.alignTop), opt.behavior === 'smooth', offset, recheck)) {
          if (s && s.cancel) s.cancel();
          return keep(node, { scroller: scroller, capture: false });
        }
      }
      var b = boardOwner(scroller);
      if (b) {
        opt = opt || {};
        if (opt.prepare) opt.prepare();
        var r = node.getBoundingClientRect(), edge = scrollerTop(scroller);
        var offset = typeof opt.readingOffset === "number" ? viewport(scroller).top + 1 - edge + opt.readingOffset :
          typeof opt.offset === "number" ? opt.offset : opt.block === "start" ? 0 : (scroller.clientHeight - r.height) / 2;
        var destination = typeof opt.top === "number" ? opt.top : opt.centerVisible ?
          centeredTop(scroller, r, scroller.getBoundingClientRect(), typeof opt.clearance === "function" ? opt.clearance() : opt.clearance || 0, opt.alignTop) :
          scroller.scrollTop + r.top - edge - offset;
        b.jump(destination, { behavior: opt.behavior === 'smooth' && win.matchMedia && win.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : opt.behavior, knownTop: scroller.scrollTop, max: scroller.scrollHeight - scroller.clientHeight, onEnd: opt.onEnd });
        return keep(node, { scroller: scroller, capture: false });
      }
      if (opt && opt.prepare && s) {
        if (s.cancel) s.cancel(); else s.handle.end();
        s = null;
      }
      if (!s || !s.follow) s = start(scroller);
      if (opt && opt.onEnd) s.ends.push(opt.onEnd);
      if (opt && opt.prepare) opt.prepare();
      s.jump(node, opt || {});
      return s.handle;
    }
    function start(scroller) {
      var o = owner(scroller);
      if (o.transaction) o.transaction.cancel();
      if (o.pin) o.pin.end();
      o.state = 'explicit-jump-follow';
      var s = { ends: [], ro: null, done: false };
      var main = scroller === docScroller();
      function apply() {
        if (s.done) return;
        if (s.follow) s.follow.align();
        o.wrote = scroller.scrollTop;
      }
      function end(reason) {
        if (s.done) return;
        s.done = true;
        if (s.follow) s.follow.off();
        sessions.delete(scroller);
        if (s.ro) s.ro.disconnect();
        if (o.state === 'explicit-jump-follow') o.state = 'idle';
        o.wrote = scroller.scrollTop;
        s.ends.forEach(function (fn) { fn(reason); });
      }
      s.retire = function () {
        if (s.done) return;
        s.done = true;
        if (s.follow) s.follow.off();
        if (s.ro) s.ro.disconnect();
        sessions.delete(scroller);
      };
      s.cancel = function () { end('user'); };
      s.jump = function (node, opt) {
        if (s.follow) s.follow.off();
        var block = opt.block || "center", raf = 0, cap = 0, stable = 0, quiet = 0, last, position, held, rechecked = false, behavior;
        function off() {
          win.cancelAnimationFrame(raf);
          win.clearTimeout(cap);
        }
        // Centered navigation re-measures every frame, so what it clears must
        // not follow the scroll it issues, or the two alternate: a sticky head
        // crossing the line where it counts, rail capsules above, the top pill
        // hiding at the scroller's home. It clears the scroller's own top
        // (clip and scroll padding), never a sticky head's rect, and the
        // caller's clearance as it stood when the jump started; later layout
        // still moves the target and is followed. The rail's offsets at the
        // destination differ from the origin's, so once the landing settles
        // the clearance is read once more, and a change lands once, the way
        // the jump began; then it holds.
        function clearance() {
          if (held === undefined) held = typeof opt.clearance === "function" ? opt.clearance() : opt.clearance || 0;
          return held;
        }
        function recheck() {
          if (!opt.centerVisible || rechecked || typeof opt.clearance !== "function") return false;
          rechecked = true;
          var was = held;
          held = undefined;
          if (Math.abs(clearance() - was) < 0.5) return false;
          position = measure();
          land(behavior);
          return true;
        }
        function measure() {
          if (typeof opt.top === 'number') return opt.top;
          var r = node.getBoundingClientRect();
          if (opt.centerVisible) return centeredTop(scroller, r, main ? null : scroller.getBoundingClientRect(), clearance(), opt.alignTop);
          var offset = typeof opt.readingOffset === 'number' ? viewport(scroller).top + 1 - scrollerTop(scroller) + opt.readingOffset :
            typeof opt.offset === 'number' ? opt.offset : block === "center" ? (scroller.clientHeight - r.height) / 2 : 0;
          return r.top - scrollerTop(scroller) + scroller.scrollTop - offset;
        }
        function align() {
          // A board morph may replace the item but retain its stable ID.
          if (!node.isConnected && node.id) node = doc.getElementById(node.id) || node;
          if (!node.isConnected || scrollerOf(node) !== scroller) { end("ended"); return; }
          var next = measure();
          // Smooth scrolling changes the viewport rect, not this content-space
          // destination. Only layout movement interrupts it with an instant fix.
          if (Math.abs(next - position) >= 0.5) {
            land('instant');
            stable = 0; quiet = 0;
            position = next;
          }
        }
        function frame(t) {
          if (s.done) return;
          raf = 0;
          align();
          if (s.done) return;
          var current = scroller.scrollTop;
          if (last !== undefined && Math.abs(current - last) < 0.5) {
            if (!stable++) quiet = t;
            if (stable >= 5 && t - quiet >= 150) {
              if (recheck()) { stable = 0; quiet = t; last = undefined; raf = win.requestAnimationFrame(frame); return; }
              end("settled"); return;
            }
          } else { stable = 0; quiet = t; }
          last = current;
          raf = win.requestAnimationFrame(frame);
        }
        function land(behavior) {
          if (opt.centerVisible || typeof opt.top === 'number' || typeof opt.offset === 'number' || typeof opt.readingOffset === 'number') scroller.scrollTo({ top: measure(), behavior: behavior });
          else scroller.scrollTo({ top: measure(), behavior: behavior });
          o.wrote = scroller.scrollTop;
        }
        s.follow = { align: align, off: off };
        position = measure();
        var reduced = win.matchMedia && win.matchMedia("(prefers-reduced-motion: reduce)").matches;
        behavior = reduced ? "instant" : opt.behavior || "instant";
        land(behavior);
        cap = win.setTimeout(function () { end("cap"); }, 2000);
        raf = win.requestAnimationFrame(frame);
      };
      // A swap settling on another anchor must not end explicit navigation.
      // A following navigation re-aligns from its own observer and frames,
      // so a scheduler settle owes it no write.
      s.handle = { scroller: scroller, apply: apply, measure: function () { return null; }, end: function () { if (!s.follow) end("ended"); } };
      if (win.ResizeObserver) {
        s.ro = new win.ResizeObserver(function () { if (!s.done) apply(); });
        (main ? [doc.body] : Array.prototype.slice.call(scroller.children)).forEach(function (el) { if (el) s.ro.observe(el); });
      }
      sessions.set(scroller, s);
      return s;
    }
    // own(scrollers) creates the scroll owners together (each one writes
    // overflow-anchor), so a capture's reads that follow share one layout.
    function own(list) { list.forEach(function (s) { owner(s); }); }
    function keeping(scroller) { var b = boardOwner(scroller); if (b) return b.keeping(); var s = sessions.get(scroller); return s ? s.handle : null; }
    // snapshot() is a read-only exposure view for one synchronous pass with
    // no DOM write inside it: each scroller's viewport and each ancestor's
    // scroller are measured once. Per-node keep(capture:false).visible
    // rescans every sticky head, which over a whole board's panels froze
    // every board update for ~1 s (100 topics).
    function snapshot() {
      var views = new Map(), under = new Map(), rects = new Map(), visibility = new Map();
      function read(node) { if (!rects.has(node)) rects.set(node, node.getBoundingClientRect()); return rects.get(node); }
      var overview = inOverviewMode();
      function scroller(node) {
        var parent = node && node.parentElement;
        if (parent && under.has(parent)) return under.get(parent).scroller;
        var cached = scrollerCacheLookup(node, overview);
        if (cached) return cached.scroller;
        var chain = [], parents = [], states = [], found = null, speculative = false, hitTerminal = false, localHit = false;
        for (var p = parent; p && p !== doc.body && p !== doc.documentElement; p = p.parentElement) {
          if (under.has(p)) {
            localHit = true;
            var hit = under.get(p);
            found = hit.scroller;
            if (hit.speculative) speculative = true;
            if (hit.hitTerminal) hitTerminal = true;
            break;
          }
          var state = scrollerAncestorState(p, overview);
          chain.push(p);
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
        var entry = { scroller: found, speculative: speculative, hitTerminal: hitTerminal };
        chain.forEach(function (c) { under.set(c, entry); });
        if (scrollerCache && node && typeof node === "object" && !speculative && !localHit && parents.length) {
          scrollerCache.set(node, { scroller: found, parents: parents, states: states, overview: overview, gen: layoutGen, hitTerminal: hitTerminal });
        }
        return found;
      }
      // rendered() reads style (checkVisibility): once per node per pass.
      var shown = new Map();
      function cachedRendered(node) {
        if (!shown.has(node)) shown.set(node, rendered(node));
        return shown.get(node);
      }
      function visible(node) {
        if (visibility.has(node)) return visibility.get(node);
        if (!cachedRendered(node)) { visibility.set(node, false); return false; }
        var s = scroller(node), v = views.get(s);
        if (!v) { v = viewport(s, read); views.set(s, v); }
        var result = exposed(node, s, v, read);
        visibility.set(node, result);
        return result;
      }
      return { scroller: scroller, visible: visible, rendered: cachedRendered };
    }
    return { invalidate: invalidate, watch: subscribe, unwatch: unwatch, sweep: sweep, dispose: dispose, seen: seen, keep: keep, pin: pin, pinning: pinning, idle: idle, place: place, keeping: keeping, jump: jump, bands: bands, snapshot: snapshot, rendered: rendered, own: own, owner: owner };
  }
