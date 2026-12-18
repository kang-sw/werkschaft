  // --- keyed frame reuse: a changed topic keeps its unchanged entry frames --
  // An entry frame (data-doc-key entry:eN) is immutable per entry, so inside
  // a changed topic an incoming entry placeholder takes the old topic's
  // mounted frame of the same data-doc-key and the same data-srcdoc (the
  // same key need not mean the same document: image inlining and relay
  // lists change it); each old frame pairs once, so duplicate keys pair off
  // one by one. Only Element.moveBefore keeps a frame's document across a
  // move, and only between connected nodes: frameKeep moves the paired old
  // frames into a hidden holder on the page before anything detaches them,
  // and frameKept moves each into its placeholder's place, the placeholder
  // dropped, once the new section stands on the page. A placeholder that
  // stays unpaired is mounted as usual (mountFrames). A frame a graft holds
  // (frameGraft's chain) and the topic-body frame (topic:, a stable key over
  // changing content) are never paired. Without moveBefore nothing is kept.
  function frameKeep(changed) {
    if (!changed.length || !doc.body) return null;
    var move = !!doc.body.moveBefore;
    var pairs = [];
    changed.forEach(function (c) {
      // Timeline anchors can become inert gaps after an append. Replay only
      // already-admitted rows before looking for their frame placeholders;
      // the normal post-morph restore still owns folds, mounting and layout.
      if (move && window.wbHistory) window.wbHistory.prepare(c.n, window.wbHistory.capture(c.old));
      function frameKeepKey(el) {
        if (el.hasAttribute("data-mockup-sha")) return "m\n" + el.getAttribute("data-doc-key") + "\n" + el.getAttribute("data-mockup-sha");
        if (el.hasAttribute("data-srcdoc")) return "s\n" + el.getAttribute("data-doc-key") + "\n" + el.getAttribute("data-srcdoc");
        return "";
      }
      var held = c.g ? c.g.oc[0] : null, olds = {};
      var sheet = c.old.querySelector(".entry-panel[data-max]");
      var views = new Map();
      function livePanel(f) {
        var panel = f.closest(".entry-panel");
        return panel && /^p[1-9][0-9]*$/.test(panel.id) ? panel.id : "";
      }
      q('iframe.doc-frame[data-doc-key^="entry:"]:not(.doc-frame-next)', c.old).forEach(function (f) {
        if (f === held || (sheet && sheet.contains(f))) return;
        if (f.wbViewState) {
          var id = livePanel(f);
          if (id) views.set(id, views.has(id) ? null : f.wbViewState);
        }
        if (!move) return;
        var k = frameKeepKey(f);
        if (!k) return;
        (olds[k] = olds[k] || []).push(f);
      });
      q('div.doc-frame[data-doc-key^="entry:"]', c.n).forEach(function (p) {
        if (c.g && (p === c.g.nc[0] || (c.g.sheet && c.g.sheet.next.contains(p)))) return;
        // Scope the handoff to the changed topic and the current panel.
        // Its former eN can also be present in the historical row.
        if (views.size && p.hasAttribute("data-srcdoc")) {
          var id = livePanel(p);
          if (views.get(id)) p.wbViewState = views.get(id);
        }
        if (!move) return;
        var k = frameKeepKey(p);
        var list = k ? olds[k] : null;
        if (list && list.length) {
          var match = list.shift();
          if (!match.wbViewState || livePanel(match) === livePanel(p)) pairs.push({ f: match, p: p });
        }
      });
    });
    if (!pairs.length) return null;
    var holder = doc.createElement("div");
    holder.hidden = true;
    doc.body.appendChild(holder);
    pairs.forEach(function (x) { holder.moveBefore(x.f, null); });
    return { holder: holder, pairs: pairs };
  }
  function frameKept(r) {
    if (!r) return;
    r.pairs.forEach(function (x) {
      var at = x.p.parentNode;
      if (!at || !x.p.isConnected) return;
      at.moveBefore(x.f, x.p);
      at.removeChild(x.p);
      if (x.f.hasAttribute && (x.f.hasAttribute("data-mockup-src") || x.f.classList && x.f.classList.contains("mockup-frame")) && window.WsCards && window.WsCards.syncMockupElement) {
        window.WsCards.syncMockupElement(x.f);
      }
    });
    r.holder.parentNode.removeChild(r.holder);
  }
  // --- a changed topic's body frame, double-buffered --------------------------
  // A changed topic's new section would bring a new body frame, blank until
  // its document loads and reports a height. Instead, when the topic stays
  // open and its old section would stay where it stands, or the browser
  // can move it without reloading its frame (frameGrafts), the old section
  // is kept: its content becomes the new section's, except the
  // path down to the old body frame, and the new frame loads beside the old
  // one, unseen and out of the layout (.doc-frame-next), at the old one's
  // height. Once the new frame has loaded and drawn, it takes the old one's
  // place in the same frame (frameShow, frameReveal); one that never loads
  // shows after frameRevealMs anyway.
  var frameRevealMs = 1500;
  // frameChain is the path from frame f up to section sec, f first, or null.
  function frameChain(f, sec) {
    var c = [];
    for (var x = f; x && x !== sec; x = x.parentNode) c.push(x);
    return x === sec ? c.concat(sec) : null;
  }
  // frameGraftable returns the graft of new section n into old section old
  // (both open, each with a body frame of the same topic document on paths
  // of the same shape), or null.
  function frameGraftable(old, n) {
    if (old.classList.contains("closed") || n.classList.contains("closed")) return null;
    var of = q(".doc-frame:not(.doc-frame-next)", old)[0], nf = q(".doc-frame", n)[0];
    if (!of || !nf || of.getAttribute("data-doc") !== nf.getAttribute("data-doc")) return null;
    // A panel-only topic's first frame is an entry, not a body to reload:
    // leave it to frameKeep's key-and-document match like every other panel.
    if (!/^topic:/.test(of.getAttribute("data-doc-key") || "")) return null;
    var oc = frameChain(of, old), nc = frameChain(nf, n);
    if (!oc || !nc || oc.length !== nc.length) return null;
    // The frames themselves may differ in kind (a mounted iframe, an
    // incoming placeholder: frameGraft mounts it).
    for (var i = 1; i < oc.length; i++) if (oc[i].tagName !== nc[i].tagName) return null;
    return { old: old, n: n, oc: oc, nc: nc };
  }
  // frameGrafts returns the grafts that move nothing settling el into want
  // would not move anyway, each graft's new section standing for its old
  // one: moving a frame reloads it, so a topic whose old section would move
  // (an update moves its topic to the head), or would push kept topics
  // around it, takes its new section as before. When the grafts together
  // move something, each one that alone moves nothing is kept, if those
  // together still move nothing. Where the browser has Element.moveBefore,
  // settle moves a kept node without reloading its frames (cards.js), so
  // every graft is kept, whatever moves.
  function frameGrafts(el, want, grafts) {
    if (!grafts.length || el.moveBefore) return grafts;
    var base = settleMoves(el, want);
    function still(gs) {
      var by = new Map(gs.map(function (g) { return [g.n, g.old]; })), ok = true;
      settleMoves(el, want.map(function (n) { return by.get(n) || n; })).forEach(function (n) { if (!base.has(n)) ok = false; });
      return ok;
    }
    if (still(grafts)) return grafts;
    var each = grafts.filter(function (g) { return still([g]); });
    return each.length && still(each) ? each : [];
  }
  // settleMoves returns the nodes already in el that settling el into want
  // moves. It replays WsCards.settle (cards.js) on a list: keep the two in
  // step.
  function settleMoves(el, want) {
    var keep = new Set(want), moved = new Set(), i = 0;
    var cur = Array.prototype.filter.call(el.childNodes, function (n) { return keep.has(n); });
    want.forEach(function (n) {
      if (cur[i] === n) { i++; return; }
      var j = cur.indexOf(n);
      if (j >= 0 && n.nodeType === 1 && n.hasAttribute("data-card")) {
        var past = cur.splice(i, j - i);
        past.forEach(function (p) { moved.add(p); });
        cur.splice.apply(cur, [i + 1, 0].concat(past));
      } else {
        if (j >= 0) { moved.add(n); cur.splice(j, 1); }
        cur.splice(i, 0, n);
      }
      i++;
    });
    return moved;
  }
  // Keep the sticky header and its rail-owned state through a topic morph.
  // Server attributes still win except for the rail's live geometry.
  function keepTopicHead(old, next) {
    var head = old.querySelector(".tophead"), incoming = next.querySelector(".tophead");
    if (!head || !incoming) return;
    var stuck = head.classList.contains("wb-stuck"), top = head.style.getPropertyValue("--wb-rail-top");
    Array.prototype.slice.call(head.attributes).forEach(function (a) { if (!incoming.hasAttribute(a.name)) head.removeAttribute(a.name); });
    Array.prototype.forEach.call(incoming.attributes, function (a) { if (head.getAttribute(a.name) !== a.value) head.setAttribute(a.name, a.value); });
    if (stuck) head.classList.add("wb-stuck");
    if (top) head.style.setProperty("--wb-rail-top", top);
    if (head.innerHTML !== incoming.innerHTML) head.innerHTML = incoming.innerHTML;
    incoming.parentNode.replaceChild(head, incoming);
  }
  // frameGraft moves g's new section content into its old section, level by
  // level down the frame's path: each kept element takes the new element's
  // attributes and children, except its child on the path, which stays.
  // At the bottom an unchanged document stays live; a changed frame goes
  // in after the old one, pending.
  function frameGraft(g) {
    var owner = window.WsBoardScroll, token = owner && owner.beginUpdate("graft");
    try {
    var of = g.oc[0], mounted = of.tagName === "IFRAME";
    var same = of.getAttribute("data-doc-key") === g.nc[0].getAttribute("data-doc-key") && of.getAttribute("data-srcdoc") === g.nc[0].getAttribute("data-srcdoc");
    if (same) of.wbOut = false;
    // The next frame of a mounted frame is mounted before it goes in, and
    // before anything holds it (expandos, the load listener): a placeholder
    // would show nothing to reveal. The next frame of an unmounted one (a
    // closed fold, a topic far from the view) is a placeholder that simply
    // takes the old one's place: the topic mounts it once it comes near
    // (viewport bands).
    if (!same && mounted && g.nc[0].tagName !== "IFRAME") g.nc[0] = mountFrame(g.nc[0]);
    var nf = g.nc[0];
    if (!same && mounted) frameNext(nf, of);
    for (var i = g.oc.length - 1; i > 0; i--) {
      var oa = g.oc[i], na = g.nc[i], oc = g.oc[i - 1], nc = g.nc[i - 1], before = true;
      var keepOverviewLive = i === g.oc.length - 1 && oa.hasAttribute("data-overview-live");
      var keepOverviewHere = i === g.oc.length - 1 && oa.classList.contains("overview-here");
      Array.prototype.slice.call(oa.attributes).forEach(function (a) { if (!na.hasAttribute(a.name)) oa.removeAttribute(a.name); });
      Array.prototype.forEach.call(na.attributes, function (a) { if (oa.getAttribute(a.name) !== a.value) oa.setAttribute(a.name, a.value); });
      if (keepOverviewLive) oa.setAttribute("data-overview-live", "");
      if (keepOverviewHere) oa.classList.add("overview-here");
      var head = oa.querySelector(":scope > .tophead");
      if (head && na.querySelector(":scope > .tophead")) keepTopicHead(oa, na);
      Array.prototype.slice.call(oa.childNodes).forEach(function (c) { if (c !== oc) oa.removeChild(c); });
      Array.prototype.slice.call(na.childNodes).forEach(function (c) {
        if (c === nc) { before = false; if (c === nf && !same) oa.appendChild(c); }
        else if (before) oa.insertBefore(c, oc);
        else oa.appendChild(c);
      });
    }
    if (!same && !mounted) of.parentNode.removeChild(of);
    } finally { if (token) { owner.applyGeometryDelta("graft", { layout: true }); owner.commitUpdate(token); } }
  }
  // frameNext makes nf the pending next frame of mounted frame of.
  function frameNext(nf, of) {
    nf.classList.add("doc-frame-next");
    nf.setAttribute("tabindex", "-1");
    nf.setAttribute("aria-hidden", "true");
    nf.wbNext = true;
    nf.wbOld = of;
    of.wbOut = true;
    // A later morph can detach the pair before the session ends. Keep
    // cancellation reachable until either the paint or the fallback wins.
    var pending = frameNext.pending || (frameNext.pending = new Set());
    pending.add(nf);
    nf.addEventListener("load", function () { if (nf.wbNext) frameShow(nf); }, { once: true });
    var timer = setTimeout(function () { timer = 0; frameReveal(nf); }, frameRevealMs);
    nf.wbCancelReveal = function () {
      if (timer) clearTimeout(timer);
      if (nf.wbRevealFrame) cancelAnimationFrame(nf.wbRevealFrame);
      nf.wbRevealFrame = 0;
      nf.wbCancelReveal = null;
      pending.delete(nf);
    };
  }
  // frameShow reveals pending frame f once it has loaded and drawn: a
  // frame revealed in the frame it loads in can still show blank for a
  // frame, so the reveal waits two frames more.
  function frameShow(f, secondPaint) {
    if (f.wbShowing && !secondPaint) return;
    f.wbShowing = true;
    f.wbRevealFrame = requestAnimationFrame(function () {
      if (!f.wbCancelReveal) return;
      f.wbRevealFrame = 0;
      if (secondPaint) frameReveal(f);
      else frameShow(f, true);
    });
  }
  // frameReveal shows pending frame f in its old frame's place, at the old
  // frame's height, and asks it for its height, which the frame message
  // handler sets (easing to it in a moving swap, wbGrow). A frame no longer
  // on the page (a later swap replaced it) is left alone.
  function frameReveal(f) {
    if (f.wbCancelReveal) f.wbCancelReveal();
    if (!f.wbNext || !f.isConnected) return;
    // The reader can select the outgoing document during the two paints.
    // Resume only this graft on collapse, without keeping a detached pair alive.
    if (f.wbOld && window.WsBoardSelection && window.WsBoardSelection.frameActive(f.wbOld)) {
      f.wbOld.wbPausedReveal = new WeakRef(f);
      return;
    }
    var scrollOwner = window.WsBoardScroll, update = scrollOwner && scrollOwner.beginUpdate("frame-reveal");
    try {
    var w = window.wbHistory, kept = w && w.keep ? w.keep(f) : null;
    f.wbNext = false;
    f.classList.remove("doc-frame-next");
    if (f.wbViewReset) frameViewNotice(f);
    f.removeAttribute("tabindex");
    f.removeAttribute("aria-hidden");
    var o = f.wbOld;
    f.wbOld = null;
    if (o && o.parentNode) o.parentNode.removeChild(o);
    if (kept) kept.apply();
    postDoc(f, { wbDoc: "size" });
    } finally {
      if (kept && kept.end) kept.end();
      if (update) { scrollOwner.applyGeometryDelta("frame-reveal", { layout: true }); scrollOwner.commitUpdate(update); }
    }
  }
  function reducedMotion() { return !!(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches); }
  // Owner captures of inner scrollers only: the current card (a history load or
  // a frame height in it moves what its reader sees) and the docked panes. The
  // board's outer scroll (#bcol) is never captured: its center anchor holds it
  // through the board batch. A node of another board card is not read at all.
  function boardKeep(nodes) {
    var w = window.wbHistory, handles = [], scrollers = new Set(), resolved = new Map(), firsts = [];
    if (!w || !w.keep) return null;
    var cur = anchorCurrent(), main = region("board");
    var list = nodes || boardBoxes().filter(function (b) { return b !== main; }).map(function (b) { return b.firstElementChild || b; })
      .concat(cur ? [cur.firstElementChild || cur] : []);
    var lookup = w.snapshot && w.snapshot();
    list.forEach(function (n) {
      if (main && main.contains(n) && anchorOwner(n) !== cur) return;
      if (!(lookup && lookup.rendered ? lookup.rendered(n) : !w.rendered || w.rendered(n))) return;
      var s = lookup ? lookup.scroller(n) : w.keep(n, { capture: false }).scroller;
      resolved.set(n, s);
      if ((s && s.id === "bcol") || scrollers.has(s)) return;
      scrollers.add(s);
      firsts.push({ n: n, s: s });
    });
    if (w.own) w.own(firsts.map(function (f) { return f.s; }));
    firsts.forEach(function (f) { handles.push(w.keep(f.n, { scroller: f.s })); });
    return { scroller: function (n) { return resolved.get(n); }, h: { apply: function () { handles.forEach(function (h) { h.apply(); }); }, end: function () { handles.forEach(function (h) { if (h.end) h.end(); }); } } };
  }
  // A reload keeps only the current card's key (dashboard-board-anchor.js).
  function boardSaveReload() {}
  function boardRestoreReload() { anchorInit(); }
  if (framed) window.wsSaveBoardReload = boardSaveReload;
  // A staging pass reads exposure through one wbHistory.snapshot: nothing
  // writes the DOM inside it, so each scroller's viewport (a scan of every
  // sticky head) is measured once rather than once per node checked.
  // The snapshot also freezes rendered() per node for the pass, so nothing
  // inside may hide a node or toggle a details.
  function boardWithSnap(fn) {
    var outer = boardSnap, w = window.wbHistory;
    if (!outer && w && w.snapshot) boardSnap = w.snapshot();
    try { return fn(); } finally { boardSnap = outer; }
  }
  function boardExposed(n) {
    if (!n || n.isConnected === false) return false;
    var w = window.wbHistory, main = region("board");
    if (main && main.contains(n)) return anchorExposed(n);
    if (boardSnap) return boardSnap.visible(n);
    if (w && w.rendered && !w.rendered(n)) return false;
    return !!(w && w.keep && w.keep(n, { capture: false }).visible(n));
  }
  function boardScroller(n) {
    var w = window.wbHistory;
    if (!n || (w && w.rendered && !(boardSnap && boardSnap.rendered ? boardSnap.rendered(n) : w.rendered(n)))) return null;
    return boardSnap ? boardSnap.scroller(n) : w && w.keep ? w.keep(n, { capture: false }).scroller : null;
  }
  // Canonical panel/article bytes, including inert history pages unless
  // shown is set: a row folded into a history gap's template is not on
  // screen. Live DOM is used only for exposure/identity, never as an
  // incoming snapshot.
  function boardPanelNodes(n, shown) {
    var nodes = q(".entry-panel, .wb-entry:not(.panel), .doc-frame", n).filter(function (p) {
      return !p.classList.contains("doc-frame") || !p.closest(".entry-panel");
    });
    if (!shown) q("template", n).forEach(function (t) { if (t.content) nodes = nodes.concat(boardPanelNodes(t.content)); });
    return nodes;
  }
  // The mounted panels only: inert history pages are never exposed. admit,
  // when given, rejects a panel before any visibility read of it.
  function boardLivePanels(n, admit) {
    var w = window.wbHistory;
    return q(".entry-panel, .wb-entry:not(.panel), .doc-frame", n).filter(function (p) {
      return (!admit || admit(p)) && (!w || !w.rendered || w.rendered(p)) && (!p.classList.contains("doc-frame") || !p.closest(".entry-panel"));
    });
  }
  // Inert history pages compared by bytes. A row hydrated from one is mounted
  // but absent from the shown rows, so only unchanged pages may skip the
  // exposure check: a rewrite inside a page must still stage a reader of it.
  function boardSameInert(a, b) {
    var x = q("template", a), y = q("template", b);
    return x.length === y.length && x.every(function (t, i) { return t.innerHTML === y[i].innerHTML; });
  }
  function boardPanelKey(n) { return n.id || n.getAttribute("data-key") || n.getAttribute("data-entry") || n.getAttribute("data-doc-key"); }
  function boardPanelMap(list) {
    var m = new Map();
    list.forEach(function (p) { var k = boardPanelKey(p); if (!m.has(k)) m.set(k, p); });
    return m;
  }
  function boardFullscreenPanel(n) {
    return !!(n && n.matches && n.matches(".entry-panel[data-max]"));
  }
  // An exposed panel blocks when its shown bytes change or it leaves the
  // shown rows: a new log entry that slides the server window over the row
  // being read folds that row into the gap's template, which is a change.
  function boardRenderBlockers(live, old, incoming) {
    // A maximized individual panel is already the user's deliberate full-screen
    // target. Its bytes may follow the stream; topic cards and every other
    // exposed panel remain blockers so their scroll/input protections stay put.
    var before = incoming && boardPanelNodes(old, true), after = incoming && boardPanelNodes(incoming, true);
    // Metadata-only updates cannot change any exposed row. Avoid measuring
    // the board viewport when the canonical shown bytes and the inert history
    // pages (the source of hydrated rows) are all unchanged.
    if (incoming && before.length === after.length && before.every(function (p, i) { return p.outerHTML === after[i].outerHTML; }) &&
      boardSameInert(old, incoming)) return [];
    var max = live.querySelector(".entry-panel[data-max]");
    function follows(p) {
      var owner = p.closest("[data-panel]");
      // A repost also changes its version counts and prior links in history.
      return boardFullscreenPanel(p) || !!(max && owner && max.closest("[data-panel]").getAttribute("data-panel") === owner.getAttribute("data-panel"));
    }
    var exposed = boardLivePanels(live).filter(function (p) { return boardExposed(p) && !follows(p); });
    if (!incoming) {
      var allExposed = boardLivePanels(live).some(boardExposed);
      return exposed.length ? exposed : allExposed ? [] : boardExposed(live) ? [live] : [];
    }
    var was = boardPanelMap(before), now = boardPanelMap(after);
    var changed = exposed.filter(function (p) {
      var key = boardPanelKey(p), a = was.get(key), b = now.get(key);
      return !a || !b || a.outerHTML !== b.outerHTML;
    });
    if (exposed.length > 1) {
      var keys = exposed.map(boardPanelKey);
      var span = function (list) {
        var indices = list.map(function (p, i) { return keys.indexOf(boardPanelKey(p)) >= 0 ? i : -1; }).filter(function (i) { return i >= 0; });
        return indices.length ? list.slice(Math.min.apply(Math, indices), Math.max.apply(Math, indices) + 1).filter(function (p) { return !follows(p); }).map(function (p) { return p.outerHTML; }).join("\n") : "";
      };
      if (span(before) !== span(after)) return exposed;
    }
    return changed;
  }
  function boardRecordPending() {
    // The latest input owns the bytes. Keep a single scalar badge entry per
    // outstanding topic, including holds that survived explicit navigation.
    boardOffered = null;
    boardChanges = Object.keys(boardPending).map(function (k) { return { names: [k] }; });
  }
  // A send grants no blanket exemption to its topic: a simultaneous agent
  // rewrite is still external. Server-rendered owner receipts identify the
  // new rows. Admit them alone when the same snapshot also changes panels.
  function boardOwnerSnapshot(old, next) {
    if (!old || !next) return null;
    var known = new Set(q('.wb-entry.owner', old).map(function (n) { return n.id; }));
    var arrivals = q('.wb-entry.owner', next).filter(function (n) { return !known.has(n.id); });
    if (!arrivals.length) return null;
    function external(n) { return !n.classList.contains('owner'); }
    var before = boardPanelNodes(old).filter(external), after = boardPanelNodes(next).filter(external);
    var changed = before.length !== after.length || before.some(function (n, i) { return boardPanelKey(n) !== boardPanelKey(after[i]) || n.outerHTML !== after[i].outerHTML; });
    if (!changed) return { source: next, external: false };
    var partial = old.cloneNode(true), admitted = [];
    arrivals.forEach(function (n) {
      var h = n.closest('.wb-history'), key = h && h.getAttribute('data-history');
      var target = q('.wb-history', partial).find(function (p) { return p.getAttribute('data-history') === key; });
      if (target) { target.querySelector('.history-live').appendChild(n.cloneNode(true)); admitted.push(n.id); }
    });
    if (!admitted.length) return null;
    partial.setAttribute('data-th', topicSeen(old) + ':owner:' + admitted.join(','));
    return { source: partial, external: true };
  }
  // User closes are scoped to this session's lifetime, including resets that
  // reuse the same rid/incarnation. boardOwn is replaced by session reset.
  var boardUserCloses = new Map();
  onSessionReset(function () {
    boardUserCloses.forEach(function (v) { clearTimeout(v.timer); });
    boardUserCloses.clear();
  });
  function boardClosePrune() {
    boardUserCloses.forEach(function (v, k) {
      if (v.scope !== boardOwn || v.rid !== rid || v.incarnation !== boardIncarnation) {
        clearTimeout(v.timer); boardUserCloses.delete(k);
      }
    });
  }
  doc.addEventListener("wb-topic-close-admission", function (event) {
    boardClosePrune();
    var v = event.detail;
    if (!v || v.rid !== rid || v.incarnation !== boardIncarnation || typeof v.topic !== "string") return;
    var old = boardUserCloses.get(v.topic);
    if (v.phase === "start") {
      if (old) clearTimeout(old.timer);
      var marker = { rid: v.rid, incarnation: v.incarnation, scope: boardOwn, attempt: v.attempt };
      marker.timer = setTimeout(function () { boardUserCloses.delete(v.topic); }, 60000);
      boardUserCloses.set(v.topic, marker);
    } else if (v.phase === "cancel" && old && old.attempt === v.attempt) {
      if (old) clearTimeout(old.timer);
      boardUserCloses.delete(v.topic);
    } else if (v.phase === "confirmed" && old && old.attempt === v.attempt) {
      // Retry canonical bytes through ordinary staging: other topics retain
      // their guards, even when this close was buffered before HTTP success.
      boardFlushViewed(false, true);
    }
  });
  function boardAdmitUserCloses(topics) {
    boardClosePrune();
    boardUserCloses.forEach(function (v, k) {
      if (!topics[k] || !topics[k].classList.contains("closed")) return;
      boardImmediate[k] = true;
      clearTimeout(v.timer); boardUserCloses.delete(k);
    });
  }
  function boardStageInput(input) { return boardWithSnap(function () { return boardStageSnap(input); }); }
  // Legacy replacement needs a whole section. Visibility is a soft guard,
  // while a selection or live edit survives even an explicit apply.
  function boardGuards(holds, hardOnly) {
    var keys = new Set(), popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    function protect(k, reason) {
      if (!k) return;
      keys.add(k);
      if (holds && holds[k] !== "selection") holds[k] = reason;
    }
    function protectNode(el) {
      var section = el && el.closest && el.closest("section.topic[data-topic]");
      if (section) protect(topicKey(section), "edit");
    }
    if (popup && popup.isOpen()) protect(popup.currentTarget().topic, "edit");
    if (window.WsTopicReply && window.WsTopicReply.isOpen()) protect(window.WsTopicReply.activeTopic(), "edit");
    if (window.WsBoardNotes) window.WsBoardNotes.entries().forEach(function (entry) {
      if (entry.key.indexOf("mention:") !== 0 && entry.text.trim()) protect(entry.topic, "edit");
    });
    var active = doc.activeElement;
    if (active && (/^(INPUT|TEXTAREA|SELECT)$/.test(active.tagName) || active.isContentEditable)) protectNode(active);
    if (typeof virtualComposing !== "undefined" && virtualComposing) protectNode(virtualComposing.deref());
    if (holds) boardBoxes().forEach(function (box) {
      // Include offscreen and docked owners. Avoid parsing incoming topics or
      // measuring visibility to locate a draft or an intersecting range.
      q('.wb-csr-conflict, .opt[data-opt][aria-pressed="true"], .btn[data-v][aria-pressed="true"], button.no-toggle[aria-pressed="true"], [data-no], textarea, input:not(:disabled)', box).forEach(function (el) {
        if (/^(TEXTAREA|INPUT)$/.test(el.tagName) && (/^(checkbox|radio)$/.test(el.type) ?
          el.checked === el.defaultChecked : el.value === el.defaultValue)) return;
        protectNode(el);
      });
      var selection = window.WsBoardSelection;
      if (selection && selection.activeIn(box)) q("section.topic[data-topic]", box).forEach(function (n) {
        if (selection.activeIn(n)) protect(topicKey(n), "selection");
      });
    });
    if (!hardOnly && !boardRelease) {
      var visible = typeof anchorVisibleCards === "function" ? anchorVisibleCards() : [anchorCurrent()];
      visible.forEach(function (n) { var k = n && topicKey(n); if (k) keys.add(k); });
    }
    return Array.from(keys);
  }
  function boardStageSnap(input) {
    var prior = boardPending;
    boardPending = Object.create(null);
    boardImmediate = Object.create(null);
    if (typeof input === "string") {
      // No trustworthy topic keys. Preserve the entire live surface while
      // any interaction would be lost in a raw HTML swap.
      boardGuards(boardPending, true);
      return Object.keys(boardPending).length ? null : input;
    }
    if (!input) return input;
    // Copy descriptors, not values: an untouched topic stays an unparsed lazy
    // getter. Overrides are own data properties, since the copied setter would
    // write through to the canonical input, and carry the shown node's hash.
    var topics = Object.defineProperties(Object.create(null), Object.getOwnPropertyDescriptors(input.topics)), order = input.order.slice();
    var hashes = Object.assign(Object.create(null), input.hashes);
    // Inherited hashes describe an incoming input, not what the board shows.
    var shown = boardRendered && Object.prototype.hasOwnProperty.call(boardRendered, "hashes") ? boardRendered.hashes : null;
    function unchanged(k) { return !!(shown && shown[k] && shown[k] === hashes[k]); }
    function override(k, n) {
      Object.defineProperty(topics, k, { value: n, writable: true, enumerable: true, configurable: true });
      hashes[k] = topicSeen(n);
    }
    var holds = Object.create(null), guarded = boardGuards(holds);
    boardAdmitUserCloses(topics);
    Object.keys(boardOwn).forEach(function (k) {
      if (holds[k]) return;
      if (boardImmediate[k]) { delete boardOwn[k]; return; }
      if (unchanged(k)) return;
      var old = boardRendered && boardRendered.topics[k] || boardPaged[k];
      var own = boardOwnerSnapshot(old, topics[k]);
      if (!own) return;
      override(k, own.source); boardImmediate[k] = true; delete boardOwn[k];
      if (own.external) boardPending[k] = true;
    });
    function stage(k, live, docked) {
      if (k === null || unchanged(k)) return;
      var reason = holds[k];
      // Once the interaction ends, do not create a second, visibility-only
      // hold for the same pending revision.
      if (!reason && (boardRelease || boardImmediate[k] || prior[k] === "selection" || prior[k] === "edit")) return;
      var old = boardRendered && boardRendered.topics[k] || boardPaged[k], next = topics[k];
      if (!old || (next && topicSeen(old) === topicSeen(next))) return;
      if (!reason && (!next || !live || (docked && !boardExposed(live)) || !boardRenderBlockers(live, old, next).length)) return;
      override(k, old);
      if (!next) order.push(k);
      boardPending[k] = reason || "read";
    }
    guarded.forEach(function (k) { stage(k, holds[k] ? null : anchorNode("t:" + k), false); });
    var docked = window.WsCards && window.WsCards.docked ? window.WsCards.docked() : [];
    docked.forEach(function (n) { stage(topicKey(n), n, true); });
    // A partial input records only bytes actually admitted, never held hashes.
    boardRendered = { staged: true, topics: topics, hashes: hashes, order: order, before: input.before, after: input.after };
    return boardRendered;
  }
  function boardPendingNames() {
    var names = new Set();
    boardChanges.forEach(function (c) { c.names.forEach(function (k) { if (boardPending[k]) names.add(k); }); });
    return Array.from(names);
  }
  function boardPendingBadge() {
    var pill = window.wbPill || (window.wbPill = {});
    pill.pending = boardPendingNames().length;
    pill.home = boardHome;
    // Explicit board navigation acknowledges the same staged snapshot as home,
    // without starting a competing scroll-to-top operation.
    pill.apply = boardApplyPending;
    pill.beforeNavigate = boardBeforeNavigate;
    if (pill.update) pill.update();
  }
  function boardHeldNow(topic) {
    // A known destination may bypass another topic's draft, never a
    // selection, IME composition or an unkeyable whole-board replacement.
    return !!(deferred || boardDragHeld || Object.keys(boardPending).some(function (k) {
      if (boardPending[k] === "selection") return true;
      if (boardPending[k] !== "edit") return false;
      return !topic || topic === k || !boardLatest?.html || virtualComposing?.deref() || boardJsonComposition?.isComposing();
    }));
  }
  // One replaceable navigation and one independent shell-return continuation.
  // Retire the old intent before flushing: swap can call boardApplied inline.
  function boardApplyPending(retry, options) {
    var lifecycle = !!options?.lifecycle;
    var i = boardAfterApply.findIndex(function (job) { return job.lifecycle === lifecycle; });
    if (i >= 0) boardAfterApply.splice(i, 1)[0].cancel?.();
    var overview = window.WsOverview, holding = overview && overview.holding();
    if (!holding && Object.keys(boardPending).length) boardFlushViewed(true);
    if (!holding && !boardHeldNow(options?.topic)) return true;
    if (retry) {
      boardAfterApply.push({ retry: retry, lifecycle: lifecycle, topic: options?.topic,
        cancel: options?.cancel, generation: lifecycle ? null : anchorUserScroll });
      if (holding && !boardAfterApply.waiting) {
        var waiting = boardAfterApply.waiting = {};
        overview.after(function () {
          if (boardAfterApply.waiting !== waiting) return;
          delete boardAfterApply.waiting;
          boardApplied();
        });
      }
    }
    return false;
  }
  // User navigation acknowledges pending bytes before doing any destination
  // lookup. Only an active Overview needs a deferred continuation; edit,
  // selection, composition, drag, deferred, and unkeyed holds never queue or
  // refuse navigation.
  function boardBeforeNavigate(retry, options) {
    var overview = window.WsOverview, holding = overview && overview.holding();
    boardQ(".wb-csr-choice-notice").forEach(function (notice) { notice.remove(); });
    var i = boardAfterApply.findIndex(function (job) { return !job.lifecycle; });
    if (i >= 0) boardAfterApply.splice(i, 1)[0].cancel?.();
    if (holding) {
      if (retry) {
        boardAfterApply.push({ retry: retry, lifecycle: false, navigation: true,
          cancel: options?.cancel, generation: anchorUserScroll });
        if (!boardAfterApply.navWaiting) {
          var waiting = boardAfterApply.navWaiting = {};
          overview.after(function () {
            if (boardAfterApply.navWaiting !== waiting) return;
            delete boardAfterApply.navWaiting;
            boardApplied();
          });
        }
      }
      return false;
    }
    if (Object.keys(boardPending).length) boardFlushViewed(true);
    return true;
  }
  function boardApplied() {
    if (!boardAfterApply.length || window.WsOverview?.holding()) return;
    boardAfterApply.slice().forEach(function (job) {
      // Earlier work can synchronously apply again or reset the session.
      var i = boardAfterApply.indexOf(job);
      if (i < 0) return;
      var stale = !job.lifecycle && job.generation !== anchorUserScroll;
      if (!stale && !job.navigation && boardHeldNow(job.topic)) return;
      boardAfterApply.splice(i, 1);
      if (stale) job.cancel?.();
      else job.retry();
    });
  }
  // Only a cached shell frame's return gets this exemption, not a browser
  // tab visibility change. Restore may apply old held bytes first; keep the
  // window for the reconnect's first snapshot (or a bounded no-change wait).
  function boardReturnShown() {
    boardReturnEnd();
    boardReturnTimer = setTimeout(boardReturnEnd, 1500);
    boardReturnApply();
  }
  function boardReturnEnd() {
    clearTimeout(boardReturnTimer);
    boardReturnTimer = 0;
    boardReturnFresh = false;
  }
  function boardReturnApply() {
    if (!boardReturnTimer) return;
    if (boardApplyPending(boardReturnApply, { lifecycle: true }) && boardReturnFresh && !Object.keys(boardPending).length) boardReturnEnd();
  }
  function boardFlash(names, inView) {
    if (typeof boardReturnTimer !== "undefined" && boardReturnTimer) return;
    var targets = [];
    boardBoxes().forEach(function (box) {
      q('section.topic[data-topic]', box).forEach(function (n) {
        if (names.indexOf(topicKey(n)) < 0 || (inView && !boardExposed(n))) return;
        targets.push(n);
      });
    });
    if (!targets.length) return;
    targets.forEach(function (n) { n.classList.remove('board-fresh'); });
    void targets[0].offsetWidth;
    targets.forEach(function (n) {
      n.classList.add('board-fresh');
      clearTimeout(n.wbFreshTimer);
      n.wbFreshTimer = setTimeout(function () { n.classList.remove('board-fresh'); }, 650);
    });
  }
  // The up-arrow applies the current card's pending updates, then selects the
  // first topic in Main Board order the filter shows (the applied revision's
  // order); with none eligible the current card stays.
  function boardHome() {
    var names = boardPendingNames(), generation = anchorUserScroll;
    function go() {
      var first = anchorCards().filter(function (n) { return topicKey(n) !== null; })[0];
      if (first && generation === anchorUserScroll) {
        if (first.closest && first.closest(".dgrid.board")) {
          anchorSelect(first, { still: true });
          if (window.wbHistory && window.wbHistory.jump) {
            window.wbHistory.jump(first, { top: 0, behavior: "instant" });
          }
        } else {
          anchorSelect(first, { smooth: false });
        }
      }
      boardFlash(names, false);
    }
    var gate = window.wbPill && window.wbPill.beforeNavigate;
    if (!gate || gate(go)) go();
  }
  function boardHoldIndicators() {
    var names = boardPendingNames(), input = boardLatest && boardLatest.html;
    boardBoxes().forEach(function (box) {
      q(names.length ? 'section.topic[data-topic]' : 'section.topic[data-board-held]', box).forEach(function (n) {
        var k = topicKey(n), held = names.indexOf(k) >= 0 || !!(boardPending[k] && n.hasAttribute('data-board-held'));
        if (!held && !n.hasAttribute('data-board-held')) return;
        var tag = n.querySelector('.board-hold-tag');
        if (!held) {
          n.removeAttribute('data-board-held'); n.classList.remove('board-hold-nudge');
          if (n.wbHoldNudge) cancelAnimationFrame(n.wbHoldNudge);
          if (tag) tag.remove();
          delete n.wbHoldRevision;
          return;
        }
        var incoming = input && input.topics[k], closed = !incoming || incoming.classList.contains('closed');
        n.setAttribute('data-board-held', closed ? 'closed' : 'moved');
        if (!tag) {
          var bar = n.querySelector('.tbar');
          if (!bar) return;
          tag = doc.createElement('span'); tag.className = 'board-hold-tag'; bar.appendChild(tag);
        }
        tag.textContent = closed ? wsT("js.board.hold.closed") : wsT("js.board.hold.moved");
        var revision = incoming ? topicSeen(incoming) : 'closed';
        if (n.wbHoldRevision !== revision) {
          n.wbHoldRevision = revision;
          n.classList.remove('board-hold-nudge');
          if (n.wbHoldNudge) cancelAnimationFrame(n.wbHoldNudge);
          // Restart after a painted reset, not a forced whole-board layout
          // inside the synchronous stream admission transaction.
          n.wbHoldNudge = requestAnimationFrame(function () {
            n.wbHoldNudge = requestAnimationFrame(function () {
              n.wbHoldNudge = 0;
              if (n.isConnected && n.hasAttribute('data-board-held')) n.classList.add('board-hold-nudge');
            });
          });
        }
      });
    });
  }
  function boardScheduleFlushViewed() {
    if (boardReleaseFrame || boardReleaseTimer) return;
    if (!Object.keys(boardPending).length) return;
    var hidden = (typeof pageHidden === "function" ? pageHidden() : !!(doc && doc.hidden)) || typeof requestAnimationFrame !== "function";
    if (hidden) {
      boardReleaseTimer = setTimeout(function () {
        boardReleaseTimer = 0;
        boardFlushViewed(false, true);
      }, 0);
      return;
    }
    boardReleaseFrame = requestAnimationFrame(function () {
      boardReleaseFrame = 0;
      boardFlushViewed(false, true);
    });
  }
  function boardFlushViewed(explicit, released) {
    // Scrolling past a hard hold cannot release it. Leave any scheduled
    // editor or selection release intact until its own callback runs.
    if (!explicit && !released && !Object.keys(boardPending).some(function (k) {
      return boardPending[k] !== "selection" && boardPending[k] !== "edit";
    })) return;
    if (boardReleaseFrame && typeof cancelAnimationFrame === "function") {
      cancelAnimationFrame(boardReleaseFrame);
    }
    boardReleaseFrame = 0;
    if (typeof boardReleaseTimer !== "undefined" && boardReleaseTimer) {
      clearTimeout(boardReleaseTimer);
      boardReleaseTimer = 0;
    }
    if (!Object.keys(boardPending).length) return;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("board", "boardFlushViewed") : null;
    boardRelease = !!explicit;
    try {
      if (boardLatest) swap("board", boardLatest.hash, boardLatest.html || boardLatest.raw, true);
      boardPendingBadge();
    } finally {
      boardRelease = false;
      if (jTok) WsJank.end(jTok);
    }
  }
  function boardSelectionReleased(frame) {
    var topic = frame && frame.closest("section.topic[data-topic]");
    if (frame && frame.wbPausedReveal) {
      var next = frame.wbPausedReveal.deref();
      delete frame.wbPausedReveal;
      if (next && next.wbOld === frame) frameReveal(next);
    }
    if (topic ? boardPending[topicKey(topic)] !== "selection" :
        !Object.keys(boardPending).some(function (k) { return boardPending[k] === "selection"; })) return;
    if (boardJsonActive) boardJsonRetry();
    else boardScheduleFlushViewed();
  }
  // JSON retries are scoped at the region scheduler. Legacy delivery has no
  // projection to retry, so restage its latest input after the editor closes.
  function boardLegacyRelease(event) {
    if (boardJsonActive || !Object.keys(boardPending).some(function (k) { return boardPending[k] === "edit"; })) return;
    if (event.type === "wb:note-change") {
      var detail = event.detail;
      if (detail && (detail.reason === "input" || (detail.topic && !boardPending[detail.topic]))) return;
    } else if (!boardJsonEditorTarget(event.target)) return;
    boardScheduleFlushViewed();
  }
  doc.addEventListener("focusout", boardLegacyRelease);
  doc.addEventListener("compositionend", boardLegacyRelease);
  doc.addEventListener("wb:note-change", boardLegacyRelease);
  // Exposure no longer gates release, so nothing watches the board's units.
  function watchBoard() {}
