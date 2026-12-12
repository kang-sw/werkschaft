  // --- board card virtualization & body store --------------------------------
  // Near/mounted membership is owned solely by BoardViewport (dashboard-board-gesture.js).
  // The selected-card store follows the shown session; BoardViewport rebinds it on bind().
  function anchorStoreKey() { return "ws.dashboard.board-card." + location.pathname + location.search.replace(/&anchor=[^&]*/, ""); }
  var ANCHOR_STORE = anchorStoreKey();
  var ANCHOR_BOT = 6;
  var anchorSized = { w: 0, h: 0, bar: 0, reply: 0, padTop: 0, inset: 0, bounded: false };
  var anchorCache = null, anchorUserScroll = 0;

  var VIRTUAL_NEAR_DEFAULT = 2, virtualNearSlots = VIRTUAL_NEAR_DEFAULT;
  var virtualEvictedMeta = new Map();
  var virtualStore = new Map(), virtualExemptSet = new Set(), virtualExemptDirty = new Set(), virtualHydrating = null;
  var virtualStats = { describes: 0, prunes: 0, fullReconciles: 0, deltaReconciles: 0, slotVisits: 0, frameIndexes: 0 };
  // Only the live ask stack protects bodies; historical answer rows do not.
  var VIRTUAL_ASK_SEL = '.wb-asks';
  var VIRTUAL_KEEP_ATTRS = {
    "data-wb-virtual": true, "data-wb-offwindow": true, "data-current": true, "data-anchor-cap": true,
    "data-anchor-bot": true, "data-anchor-last": true, "data-state-filtered": true,
    "data-size": true, "tabindex": true, "data-overview-live": true, "data-max": true, "data-has-panel-max": true
  };
  var vpSlice = Array.prototype.slice;
  function vpEsc(s) { return window.CSS && window.CSS.escape ? window.CSS.escape(String(s)) : String(s).replace(/["\\]/g, "\\$&"); }
  function vpInvVirtual(k) { if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k); }
  function vpBindSec(s) { if (window.wbBindBoard) window.wbBindBoard(s); else if (window.wbForm) window.wbForm(); }

  function virtualMarkExemptDirty(n) {
    if (!n || !virtualExemptSet.size) return;
    var s = n.nodeType === 1 && n.matches && n.matches("section.topic[data-topic]") ? n : (n.closest ? n.closest("section.topic[data-topic]") : null);
    if (s && virtualExemptSet.has(s)) virtualExemptDirty.add(s);
  }
  function virtualIsItemExempt(it, node) {
    return !it || !it.isTopic || (node && node === virtualHydrating) || !!(it.docked || it.overviewLive || it.maximized || it.hasTerminal || it.hasActiveEdit || it.hasSelection);
  }
  function virtualHasActiveEdit(s) {
    if (!s) return false;
    var act = doc.activeElement;
    if (act && act !== s && s.contains && s.contains(act)) {
      var h = s.querySelector && s.querySelector(":scope > .tophead");
      if (!h || !h.contains(act) || /^(INPUT|TEXTAREA|SELECT)$/.test(act.tagName) || act.isContentEditable) return true;
    }
    if (!s.querySelectorAll) return false;
    var topic = s.getAttribute("data-topic"), popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    if (popup && popup.isOpen() && popup.currentTarget().topic === topic) return true;
    if (window.WsTopicReply && window.WsTopicReply.isOpen() && window.WsTopicReply.activeTopic() === topic) return true;
    if (s.querySelector('.wb-treply[data-treply-open="1"]')) return true;
    var notes = window.WsBoardNotes, i;
    if (notes && (notes.has("topic:" + topic) || notes.entries("panel:").some(function (entry) { return entry.topic === topic && entry.text.trim(); }) || notes.entries("item:").some(function (entry) {
      return entry.text.trim() && (entry.topic === topic || !!s.querySelector('[data-id="' + vpEsc(entry.id) + '"]'));
    }))) return true;
    var fs = s.querySelectorAll("textarea, input[type='text'], input[type='search'], input:not([type])");
    for (i = 0; i < fs.length; i++) if (!(fs[i].closest && fs[i].closest(".tophead")) && fs[i].value && String(fs[i].value).trim()) return true;
    return !!s.querySelector('.opt[data-opt][aria-pressed="true"], label.ack > input:checked, label.ck > input:checked, [data-no]');
  }
  function virtualHasHeldFrame(s) {
    if (!s || !s.querySelectorAll) return false;
    var fs = s.querySelectorAll("iframe.doc-frame");
    for (var i = 0; i < fs.length; i++) {
      var f = fs[i];
      if (f.wbNext || f.wbOut || f.wbHoldSelection || f === doc.activeElement || (typeof mpend !== "undefined" && mpend && mpend.frame === f)) return true;
    }
    return false;
  }
  function virtualDescribeNode(n) {
    virtualStats.describes++;
    var k = topicKey(n);
    if (k === null) return { key: anchorId(n), isTopic: false };
    return {
      key: "t:" + k, isTopic: true, collapsed: n.hasAttribute("data-wb-virtual"),
      docked: !!(window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(n)),
      overviewLive: !!(n.hasAttribute("data-overview-live") || (n.closest && n.closest(".overview-preview-stage"))),
      maximized: !!(n.hasAttribute("data-max") || n.hasAttribute("data-has-panel-max") || (n.querySelector && n.querySelector("[data-max]"))),
      hasTerminal: !!(n.querySelector && n.querySelector(".xterm, .tm-host")),
      hasActiveEdit: virtualHasActiveEdit(n), hasSelection: virtualHasHeldFrame(n)
    };
  }
  function virtualCaptureOpen(s) {
    if (!s || !s.querySelectorAll) return [];
    // A paired reply card is a div.entry-panel; the board's disclosure helper reads it.
    var h = s.querySelector(":scope > .tophead"), out = [], ls = s.querySelectorAll("details, div.entry-panel[data-key]");
    for (var i = 0; i < ls.length; i++) {
      var d = ls[i];
      if (!h || !h.contains(d)) out.push({ key: d.getAttribute("data-key") || "", id: d.id || "", idx: out.length, open: d.tagName === "DETAILS" ? !!d.open : wbPanelApi().isOpen(d) });
    }
    return out;
  }
  function virtualRestoreOpen(s, saved, o) {
    if (!s || !saved || !saved.length || !s.querySelectorAll) return;
    var st = !!(o && o.stashed), h = s.querySelector(":scope > .tophead"), byK = Object.create(null), byI = Object.create(null), byX = Object.create(null);
    saved.forEach(function (x) { if (x.key) byK[x.key] = x.open; else if (x.id) byI[x.id] = x.open; else byX[x.idx] = x.open; });
    var ls = s.querySelectorAll("details, div.entry-panel[data-key]"), bi = 0;
    for (var i = 0; i < ls.length; i++) {
      var d = ls[i]; if (h && h.contains(d)) continue;
      if (st && d.classList && (d.classList.contains("entry-panel") || d.classList.contains("system-run"))) { bi++; continue; }
      var k = d.getAttribute("data-key") || "", id = d.id || "", v = null;
      if (k && k in byK) v = !!byK[k]; else if (id && id in byI) v = !!byI[id]; else if (!st && !k && !id && bi in byX) v = !!byX[bi];
      if (v !== null) { if (d.tagName === "DETAILS") d.open = v; else wbPanelApi().setOpen(d, v); }
      bi++;
    }
  }
  function virtualHasAskItem(n) {
    return !!(n && n.nodeType === 1 && ((n.getAttribute && n.getAttribute("data-open-asks") === "true") || (n.matches && n.matches(VIRTUAL_ASK_SEL)) || (n.querySelector && n.querySelector(VIRTUAL_ASK_SEL))));
  }
  // Map insertion order is recency: collapse, stream stash and fetched stub install.
  // Protected and in-use bodies have a separate allowance from the idle LRU.
  var virtualSearchActive = false;
  function virtualBeginSearch() { virtualSearchActive = true; }
  function virtualEndSearch() {
    if (!virtualSearchActive) return;
    virtualSearchActive = false; virtualReclaim();
  }
  function virtualStorePut(k, rec) {
    virtualStore.delete(k); virtualStore.set(k, rec);
    virtualReclaim(k);
  }
  function virtualReclaim(inserted) {
    // Keep demand-loaded bodies searchable through the synchronous jump retry.
    if (virtualSearchActive || (typeof boardJump === "function" && boardJump.attempt && boardJump.attempt.stubPending) || virtualStore.size <= 20) return;
    var eligible = [];
    for (var pair of virtualStore) {
      var key = pair[0], r = pair[1], sec = virtualFindTopic(key);
      if (typeof boardLandingHoldsKey === "function" && boardLandingHoldsKey("t:" + key)) continue;
      var roots = (r.children || []).concat(r.stashed ? [r.stashed] : []);
      if (!sec || !sec.hasAttribute("data-wb-virtual") || virtualIsNearNode(sec) ||
          (typeof stubState !== "undefined" && stubState && (stubState.want.has(key) || stubState.mount.indexOf(sec) >= 0)) || virtualIsItemExempt(virtualDescribeNode(sec), sec) || virtualHasAskItem(sec) ||
          roots.some(function (n) { return virtualHasAskItem(n) || (n.nodeType === 1 && (virtualHasActiveEdit(n) || virtualHasHeldFrame(n) || !!n.querySelector(".xterm, .tm-host, [data-max]"))); })) continue;
      eligible.push({ key: key, rec: r, sec: sec });
    }
    var excess = eligible.length - 20;
    for (var candidate of eligible) {
      if (excess <= 0) break;
      if (candidate.key === inserted) continue;
      var key = candidate.key, r = candidate.rec, sec = candidate.sec;
      excess--;
      // Only plain scalar trees survive. Reject captures containing nodes or cycles.
      var history = null;
      try {
        var seen = new Set();
        function scalar(v) {
          if (v === null || typeof v !== "object") return typeof v !== "function";
          if (v.nodeType || seen.has(v)) return false;
          seen.add(v);
          var ok = Object.keys(v).every(function (x) { return scalar(v[x]); });
          seen.delete(v); return ok;
        }
        if (scalar(r.history)) history = JSON.parse(JSON.stringify(r.history || null));
      } catch (_) {}
      virtualEvictedMeta.set(key, { hash: sec.getAttribute("data-th"), scrollTop: r.scrollTop,
        answers: r.answers, openDetails: r.openDetails, frameH: r.frameH, history: history });
      if (typeof boardJsonForget === "function") boardJsonForget(key);
      virtualStore.delete(key);
      r.children = r.stashed = null;
      var head = sec.querySelector(":scope > .tophead");
      vpSlice.call(sec.childNodes || []).forEach(function (n) { if (n !== head) sec.removeChild(n); });
      sec.setAttribute("data-wb-virtual", "1"); sec.setAttribute("data-wb-stub", "1");
      vpInvVirtual(key);
    }
  }
  function virtualInstallStub(k, node) {
    var meta = virtualEvictedMeta.get(k);
    virtualEvictedMeta.delete(k);
    virtualStorePut(k, Object.assign({ scrollTop: 0, history: null, answers: null,
      frameH: null, openDetails: null }, meta || {}, { children: null, stashed: node }));
  }
  function virtualCaptureForCollapse(s, cold, preTop) {
    return {
      scrollTop: !cold && typeof preTop === "number" ? preTop : 0, // runs in PUBLISH: no layout read
      history: window.wbHistory && window.wbHistory.capture ? window.wbHistory.capture(s) : null,
      answers: typeof readAnswers === "function" ? readAnswers(s) : null,
      frameH: typeof frameHeights === "function" ? frameHeights(s) : null,
      openDetails: virtualCaptureOpen(s)
    };
  }
  function virtualCollapse(s, preDesc, o) {
    if (!s || s.nodeType !== 1 || !s.hasAttribute("data-topic") || s.hasAttribute("data-wb-virtual")) return false;
    if (virtualIsItemExempt(preDesc || virtualDescribeNode(s), s)) return false;
    var h = s.querySelector && s.querySelector(":scope > .tophead"), k = topicKey(s);
    if (!h || k === null) return false;
    var snap = o && o.snapshot ? o.snapshot : virtualCaptureForCollapse(s, !!(o && o.cold), o && o.preScrollTop);
    if (typeof unmountFrames === "function") unmountFrames(s);
    var raw = vpSlice.call(s.childNodes || []), ch = [], det = 0;
    for (var i = 0; i < raw.length; i++) {
      if (raw[i] === h) continue;
      ch.push(raw[i]);
      if (!virtualHasAskItem(raw[i])) {
        s.removeChild(raw[i]); det++;
        if (window.wbHistory && typeof window.wbHistory.releasePending === "function") window.wbHistory.releasePending(raw[i]);
      }
    }
    if (!det) return false;
    vpInvVirtual(k);
    virtualHoldHeight(s);
    if (typeof boardJsonForget === "function") boardJsonForget(k);
    s.setAttribute("data-wb-virtual", "1");
    virtualStorePut(k, { children: ch, scrollTop: snap.scrollTop, history: snap.history, answers: snap.answers, frameH: snap.frameH, openDetails: snap.openDetails, stashed: null });
    s.removeAttribute("data-wb-pending-frame");
    if (s.getAttribute("data-wb-offwindow") === "parked") BoardViewportDOM.hide(s, false);
    return true;
  }
  // A dehydrated card keeps its exact measured border-box height (the model's,
  // no layout read) until it hydrates, so mounting it collapsed moves nothing.
  function virtualHoldHeight(s) {
    var m = BoardViewport.model(), i = m.indexByKey.get(anchorId(s)), h = i === undefined || !m.measured[i] ? 0 : m.heights[i];
    s.style.boxSizing = h > 0 ? "border-box" : "";
    s.style.minHeight = h > 0 ? h + "px" : "";
  }
  function virtualHasPendingFrame(s) {
    if (!s || !s.querySelectorAll || (s.getAttribute && s.getAttribute("data-size") === "fold")) return false;
    var tdoc = null;
    for (var c = s.firstElementChild; c; c = c.nextElementSibling) {
      if (c.classList && c.classList.contains("tdoc") && !c.hidden) { tdoc = c; break; }
    }
    if (!tdoc || !tdoc.querySelectorAll) return false;
    var fs = tdoc.querySelectorAll(".doc-frame[data-srcdoc]");
    for (var i = 0; i < fs.length; i++) {
      var f = fs[i];
      if (f.classList && (f.classList.contains("doc-frame-next") || f.classList.contains("mockup-frame"))) continue;
      if (!f.style || !f.style.height) return true;
    }
    return false;
  }
  function virtualSyncPendingFrame(s) {
    if (!s || !s.removeAttribute) return;
    if (virtualHasPendingFrame(s)) {
      virtualHoldHeight(s);
      s.setAttribute("data-wb-pending-frame", "1");
    } else {
      s.removeAttribute("data-wb-pending-frame");
      s.style.boxSizing = s.style.minHeight = "";
    }
  }
  function virtualSyncAttrs(live, inc) {
    var keep = ["overview-here", "flash", "wb-stuck"].filter(function (c) { return live.classList && live.classList.contains(c); });
    live.className = inc.className;
    keep.forEach(function (c) { if (live.classList) live.classList.add(c); });
    vpSlice.call(live.attributes || []).forEach(function (a) { if (a.name !== "class" && !VIRTUAL_KEEP_ATTRS[a.name] && !inc.hasAttribute(a.name)) live.removeAttribute(a.name); });
    vpSlice.call(inc.attributes || []).forEach(function (a) { if (a.name !== "class" && !VIRTUAL_KEEP_ATTRS[a.name] && live.getAttribute(a.name) !== a.value) live.setAttribute(a.name, a.value); });
  }
  function virtualIsNearNode(s, slots) {
    if (!s) return true;
    var tight = typeof slots === "number";
    if (BoardViewport.free()) return BoardViewport.isNear(s, tight ? slots : undefined) || (!tight && virtualIsItemExempt(virtualDescribeNode(s)));
    var list = typeof anchorCards === "function" ? anchorCards() : [];
    var idx = anchorCache && anchorCache.indexByNode ? anchorCache.indexByNode.get(s) : list.indexOf(s);
    if (idx === undefined || idx < 0) return true;
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null);
    var ci = cur ? (anchorCache && anchorCache.indexByNode ? anchorCache.indexByNode.get(cur) : list.indexOf(cur)) : 0;
    if (ci === undefined || ci < 0) ci = 0;
    if (Math.abs(idx - ci) <= (tight ? Math.max(0, slots) : virtualNearSlots)) return true;
    return !tight && !!anchorSized.bounded && virtualIsItemExempt(virtualDescribeNode(s));
  }
  function virtualStashUpdate(live, inc) {
    if (!live || !inc || !live.hasAttribute("data-wb-virtual") || !anchorSized.bounded || virtualIsNearNode(live)) return false;
    var k = topicKey(live); if (k === null) return false;
    var closed = !!(live.classList && !live.classList.contains("closed") && inc.classList && inc.classList.contains("closed"));
    var rec = virtualStore.get(k) || virtualEvictedMeta.get(k) || { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: null };
    if (closed) {
      if (typeof forgetOpen === "function") {
        forgetOpen(live); forgetOpen(inc);
        if (rec.stashed) forgetOpen(rec.stashed);
        if (rec.children) rec.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
      }
      rec.openDetails = null;
    }
    var oldH = live.querySelector && live.querySelector(":scope > .tophead"), ans = oldH && typeof readAnswers === "function" ? readAnswers(oldH) : null;
    virtualSyncAttrs(live, inc);
    var newH = inc.querySelector && inc.querySelector(":scope > .tophead");
    if (oldH && newH) {
      live.replaceChild(newH.cloneNode(true), oldH);
      if (ans && Object.keys(ans).length) {
        if (typeof writeAnswers === "function") writeAnswers(live, ans);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(live);
      }
    }
    var curH = live.querySelector && live.querySelector(":scope > .tophead");
    vpSlice.call(live.childNodes || []).forEach(function (c) { if (c !== curH) live.removeChild(c); });
    vpSlice.call(inc.childNodes || []).forEach(function (c) { if (c !== newH && virtualHasAskItem(c)) live.appendChild(c.cloneNode(true)); });
    vpBindSec(live);
    if (typeof fmtTimes === "function") fmtTimes(live);
    rec.stashed = inc.cloneNode(true); rec.children = null;
    virtualEvictedMeta.delete(k); live.removeAttribute("data-wb-stub");
    virtualStorePut(k, rec); vpInvVirtual(k);
    return true;
  }
  function virtualTakeCollapsed(k) {
    if (k === null || k === undefined) return null;
    var rec = virtualStore.get(k) || null;
    virtualStore.delete(k); vpInvVirtual(k);
    return rec;
  }
  function virtualDropCollapsed(k) { if (k !== null && k !== undefined) { virtualStore.delete(k); virtualEvictedMeta.delete(k); vpInvVirtual(k); } }
  function virtualHydrate(s, o) {
    if (typeof s === "string") s = virtualFindTopic(s);
    if (!s || !s.hasAttribute || !s.hasAttribute("data-wb-virtual")) return false;
    var k = topicKey(s);
    if (s.hasAttribute("data-wb-stub") && (k === null || !virtualStore.has(k))) { if (typeof boardStubWant === "function") boardStubWant(s); return false; }
    var upd = !(o && o.fromReconcile) && !s.hasAttribute("data-overview-live") && !BoardScroll.applying() ? BoardScroll.beginUpdate("hydrate") : null;
    var prevHydrating = virtualHydrating;
    virtualHydrating = s;
    try {
      var rec = k !== null ? virtualStore.get(k) : null;
      s.removeAttribute("data-wb-virtual");
      if (k !== null) { virtualStore.delete(k); vpInvVirtual(k); }
      if (!virtualIsNearNode(s)) virtualExemptSet.add(s);
      if (!rec) { s.removeAttribute("data-wb-pending-frame"); s.style.boxSizing = s.style.minHeight = ""; return false; }
      var imm = !!(o && o.immediate), h = s.querySelector && s.querySelector(":scope > .tophead");
      if (rec.stashed) {
        vpSlice.call(s.childNodes || []).forEach(function (c) { if (c !== h) s.removeChild(c); });
        var sh = rec.stashed.querySelector && rec.stashed.querySelector(":scope > .tophead");
        vpSlice.call(rec.stashed.childNodes || []).forEach(function (c) { if (c !== sh) s.appendChild(c); });
        if (window.wbHistory) { window.wbHistory.init(s); if (rec.history) window.wbHistory.restore(s, rec.history); }
        if (typeof watchBoard === "function") watchBoard(s);
        if (typeof bandBoard === "function") bandBoard(s);
        virtualRestoreOpen(s, rec.openDetails, { stashed: true });
        if (typeof restoreOpen === "function") restoreOpen(s);
        if (typeof fmtTimes === "function") fmtTimes(s);
        if (typeof sweepOutImgs === "function") sweepOutImgs(s);
        if (rec.frameH && typeof setFrameHeights === "function") setFrameHeights(s, rec.frameH);
        if (imm && typeof mountFrames === "function") mountFrames(s); else if (typeof mountFramesPaced === "function") mountFramesPaced(s);
        if (rec.answers && typeof writeAnswers === "function") writeAnswers(s, rec.answers);
        if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(s);
        if (typeof indexFrames === "function") indexFrames(s);
        vpBindSec(s);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(s);
        if (typeof mermaid === "function") mermaid([s]);
        if (typeof math === "function") math([s]);
        if (typeof applySent === "function") applySent(true, s);
      } else if (rec.children) {
        for (var i = 0; i < rec.children.length; i++) s.appendChild(rec.children[i]);
        virtualRestoreOpen(s, rec.openDetails);
        if (typeof bandBoard === "function") bandBoard(s);
        if (imm && typeof mountFrames === "function") mountFrames(s); else if (typeof mountFramesPaced === "function") mountFramesPaced(s);
        if (typeof indexFrames === "function") indexFrames(s);
        vpBindSec(s);
      }
      if (window.wbRail && window.wbRail.refresh) window.wbRail.refresh();
      virtualSyncPendingFrame(s);
      if (rec.scrollTop) s.scrollTop = rec.scrollTop;
      if (typeof stubState !== "undefined" && stubState) stubState.want.delete(k);
      if (typeof boardJsonAdopt === "function") boardJsonAdopt(s);
      if (upd) BoardScroll.applyGeometryDelta("hydrate");
      return true;
    } finally { try { if (upd) BoardScroll.commitUpdate(upd); } finally { virtualHydrating = prevHydrating; } }
  }
  function virtualNodeContainsId(n, id) {
    if (!n || (n.nodeType !== 1 && n.nodeType !== 11)) return false;
    if (n.nodeType === 1 && n.id === id) return true;
    if (n.querySelector && n.querySelector("#" + vpEsc(id))) return true;
    var ts = n.querySelectorAll ? n.querySelectorAll("template") : [];
    for (var i = 0; i < ts.length; i++) if (ts[i].content && virtualNodeContainsId(ts[i].content, id)) return true;
    return false;
  }
  function virtualNodeHasLazyGap(n) {
    return !!(n && (n.nodeType === 1 || n.nodeType === 11) && ((n.nodeType === 1 && n.hasAttribute && n.hasAttribute("data-lazy")) || (n.querySelector && n.querySelector("[data-lazy]"))));
  }
  function virtualFindTopic(k) {
    if (k === null || k === undefined) return null;
    var b = typeof region === "function" ? region("board") : null;
    var hit = b && b.querySelector ? b.querySelector('section.topic[data-topic="' + vpEsc(k) + '"]') : null;
    if (hit) return hit;
    var pv = doc.querySelector ? doc.querySelector('.overview-preview-stage > section.topic[data-topic="' + vpEsc(k) + '"]') : null;
    if (pv) return pv;
    var anc = typeof anchorNode === "function" ? anchorNode("t:" + k) : null;
    return anc && !anc.hasAttribute("data-overview-placeholder") ? anc : null;
  }
  function virtualHydrateForTarget(id) {
    if (!id) return false;
    var live = $(id);
    if (live) return live.hasAttribute && live.hasAttribute("data-wb-virtual") ? virtualHydrate(live, { immediate: true }) : false;
    var found = null;
    virtualStore.forEach(function (r, k) {
      if (found !== null) return;
      if (r.stashed && virtualNodeContainsId(r.stashed, id)) { found = k; return; }
      if (r.children) for (var i = 0; i < r.children.length; i++) if (virtualNodeContainsId(r.children[i], id)) { found = k; return; }
    });
    var s = found !== null ? virtualFindTopic(found) : null;
    return s ? virtualHydrate(s, { immediate: true }) : false;
  }
  function virtualSearchRoots(t) {
    var k = typeof t === "string" ? t : topicKey(t), r = k !== null && k !== undefined ? virtualStore.get(k) : null;
    return !r ? [] : r.stashed ? [r.stashed] : (r.children ? r.children.filter(function (c) { return c && c.nodeType === 1; }) : []);
  }
  function virtualHydrateLazySearch() {
    if (!virtualStore.size || !window.wbHistory || typeof window.wbHistory.hydrateDetached !== "function") return Promise.resolve(0);
    var ns = [];
    virtualStore.forEach(function (r, k) {
      if (r.stashed && virtualNodeHasLazyGap(r.stashed)) { ns.push(k); return; }
      if (r.children) for (var i = 0; i < r.children.length; i++) if (virtualNodeHasLazyGap(r.children[i])) { ns.push(k); return; }
    });
    return ns.length ? window.wbHistory.hydrateDetached(virtualSearchRoots, ns) : Promise.resolve(0);
  }
  function virtualDrainSteps(steps) {
    var next;
    do { next = steps.next(); } while (!next.done);
    return next.value;
  }
  function virtualPrune(pKeys) { return virtualDrainSteps(virtualPruneSteps(pKeys)); }
  function* virtualPruneSteps(pKeys) {
    virtualStats.prunes++; anchorCache = null;
    virtualExemptSet.forEach(function (n) { if (!n || !n.isConnected) virtualExemptSet.delete(n); });
    virtualExemptDirty.forEach(function (n) { if (!n || !n.isConnected || !virtualExemptSet.has(n)) virtualExemptDirty.delete(n); });
    if (!virtualStore.size && !virtualEvictedMeta.size) return 0;
    var p = pKeys instanceof Set ? pKeys : (Array.isArray(pKeys) ? new Set(pKeys) : new Set());
    if (!(pKeys instanceof Set) && !Array.isArray(pKeys)) {
      var b = typeof region === "function" ? region("board") : null;
      if (b && b.querySelectorAll) b.querySelectorAll("section.topic[data-topic]").forEach(function (t) { var k = topicKey(t); if (k !== null) p.add(k); });
      (typeof anchorCards === "function" ? anchorCards(true) : []).forEach(function (t) { var k = topicKey(t); if (k !== null) p.add(k); });
    }
    if (doc.querySelectorAll) doc.querySelectorAll(".overview-preview-stage > section.topic[data-topic]").forEach(function (t) { var k = topicKey(t); if (k !== null) p.add(k); });
    var pruned = 0;
    var keys = Array.from(virtualStore.keys());
    for (var k of keys) { if (!p.has(k)) { virtualStore.delete(k); vpInvVirtual(k); pruned++; } yield; }
    for (var k of Array.from(virtualEvictedMeta.keys())) { if (!p.has(k)) virtualEvictedMeta.delete(k); yield; }
    return pruned;
  }
  function virtualBatchCollapse(nodes, cold) { return virtualDrainSteps(virtualBatchCollapseSteps(nodes, cold)); }
  function* virtualBatchCollapseSteps(nodes, cold) {
    var plan = [], i, chg = false;
    for (i = 0; i < nodes.length; i++) {
      yield;
      var n = nodes[i], d = virtualDescribeNode(n);
      if (!d.isTopic) { virtualExemptSet.delete(n); continue; }
      if (virtualIsItemExempt(d, n)) { virtualExemptSet.add(n); if (d.collapsed) plan.push({ n: n, hyd: true }); continue; }
      virtualExemptSet.delete(n);
      if (!d.collapsed) plan.push({ n: n, d: d, snap: virtualCaptureForCollapse(n, !!cold) });
    }
    for (i = 0; i < plan.length; i++) {
      yield;
      var p = plan[i];
      if (p.hyd) { if (virtualHydrate(p.n, { immediate: false, fromReconcile: true })) chg = true; }
      else if (virtualCollapse(p.n, p.d, { snapshot: p.snap })) chg = true;
    }
    return chg;
  }
  // Stub settlement resumes a full pass only while its frame budget and
  // generation hold; ordinary callers retain their synchronous path.
  function* virtualFullReconcileSteps(o) {
    if (typeof dialScrubbing !== "undefined" && dialScrubbing && !o.force) return false;
    var bnd = BoardViewport.bounded();
    var list = typeof anchorCards === "function" ? anchorCards(true) : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null), chg = false;
    if (!bnd) {
      virtualExemptSet.clear(); virtualExemptDirty.clear();
      var hid = typeof boardRevealHidden === "function" && boardRevealHidden();
      for (var k of Array.from(virtualStore.keys())) {
        yield;
        var s = virtualFindTopic(k);
        if (s && (!hid || virtualIsNearNode(s)) && virtualHydrate(s, { immediate: s === cur, fromReconcile: true })) chg = true;
      }
      yield* virtualPruneSteps();
      return chg;
    }
    var near = o.nearSet || (BoardViewport.free() ? BoardViewport.mountedSet() : null);
    if (!near) {
      near = new Set();
      for (var nd of list) { yield; if (virtualIsNearNode(nd)) near.add(nd); }
    }
    virtualStats.fullReconciles++; virtualExemptSet = new Set(); virtualExemptDirty = new Set();
    var off = [];
    for (var nd of list) {
      yield;
      virtualStats.slotVisits++;
      if (!nd || !nd.hasAttribute || !nd.hasAttribute("data-topic")) continue;
      if (near.has(nd)) { if (nd.hasAttribute("data-wb-virtual") && virtualHydrate(nd, { immediate: nd === cur, fromReconcile: true })) chg = true; }
      else off.push(nd);
    }
    if (off.length && (yield* virtualBatchCollapseSteps(off, !!o.cold))) chg = true;
    yield;
    var lp = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (lp && virtualHydrate(lp, { immediate: true, fromReconcile: true })) chg = true;
    if (o.prune) yield* virtualPruneSteps();
    return chg;
  }
  // Applies body hydration/collapse strictly from BoardViewport's mounted set.
  function virtualReconcile(o) {
    if (o && o.full && o.resumable) return virtualFullReconcileSteps(o);
    if (typeof dialScrubbing !== "undefined" && dialScrubbing && !(o && o.force)) return false;
    var bnd = BoardViewport.bounded();
    var list = typeof anchorCards === "function" ? anchorCards(!!(o && o.full)) : [];
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null), chg = false;
    if (!bnd) {
      virtualExemptSet.clear(); virtualExemptDirty.clear();
      var hid = typeof boardRevealHidden === "function" && boardRevealHidden();
      Array.from(virtualStore.keys()).forEach(function (k) { var s = virtualFindTopic(k); if (s && (!hid || virtualIsNearNode(s)) && virtualHydrate(s, { immediate: s === cur, fromReconcile: true })) chg = true; });
      if (o && o.full) virtualPrune();
      return chg;
    }
    var near = (o && o.nearSet) || (BoardViewport.free() ? BoardViewport.mountedSet() : null);
    if (!near) { near = new Set(); for (var ni = 0; ni < list.length; ni++) if (virtualIsNearNode(list[ni])) near.add(list[ni]); }
    var leaving = o && o.leaving, cold = !!(o && o.cold);
    if (leaving && !(o && o.full)) {
      virtualStats.deltaReconciles++;
      near.forEach(function (en) {
        virtualStats.slotVisits++; virtualExemptSet.delete(en); virtualExemptDirty.delete(en);
        if (en && en.hasAttribute && en.hasAttribute("data-wb-virtual") && virtualHydrate(en, { immediate: en === cur, fromReconcile: true })) chg = true;
      });
      var cands = [];
      leaving.forEach(function (ln) { virtualStats.slotVisits++; if (ln && ln.isConnected && !near.has(ln) && !ln.hasAttribute("data-wb-virtual")) cands.push(ln); });
      Array.from(virtualExemptDirty).forEach(function (ex) {
        virtualExemptDirty.delete(ex);
        if (!ex || !ex.isConnected || near.has(ex)) { virtualExemptSet.delete(ex); return; }
        if (virtualExemptSet.has(ex) && cands.indexOf(ex) < 0) cands.push(ex);
      });
      if (cands.length && virtualBatchCollapse(cands, cold)) chg = true;
    } else {
      virtualStats.fullReconciles++; virtualExemptSet = new Set(); virtualExemptDirty = new Set();
      var off = [];
      for (var i = 0; i < list.length; i++) {
        var nd = list[i]; virtualStats.slotVisits++;
        if (!nd || !nd.hasAttribute || !nd.hasAttribute("data-topic")) continue;
        if (near.has(nd)) { if (nd.hasAttribute("data-wb-virtual") && virtualHydrate(nd, { immediate: nd === cur, fromReconcile: true })) chg = true; }
        else off.push(nd);
      }
      if (off.length && virtualBatchCollapse(off, cold)) chg = true;
    }
    var lp = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (lp && virtualHydrate(lp, { immediate: true, fromReconcile: true })) chg = true;
    if (o && o.prune) virtualPrune();
    return chg;
  }
  function virtualReset() {
    anchorCache = null; anchorUserScroll = 0;
    anchorLast = anchorCap0 = anchorCapR0 = anchorCap1 = anchorLastNode = null; anchorBotNodes = [];
    virtualSearchActive = false;
    virtualStore = new Map(); virtualEvictedMeta.clear(); virtualExemptSet = new Set(); virtualExemptDirty = new Set();
  }
  window.WsBoardVirtual = {
    nearSlots: function (n) { if (typeof n === "number" && n >= 0) { virtualNearSlots = Math.floor(n); virtualReconcile({ full: true }); } return virtualNearSlots; },
    isExempt: virtualIsItemExempt, isNear: virtualIsNearNode, hydrate: virtualHydrate, hydrateForTarget: virtualHydrateForTarget,
    collapse: virtualCollapse, reconcile: virtualReconcile, markExemptDirty: virtualMarkExemptDirty, prune: virtualPrune,
    beginSearch: virtualBeginSearch, endSearch: virtualEndSearch,
    searchRoots: virtualSearchRoots, detachedNodes: virtualSearchRoots, hydrateLazySearch: virtualHydrateLazySearch,
    stats: function () { return Object.assign({}, virtualStats); },
    resetStats: function () { virtualStats.describes = virtualStats.prunes = virtualStats.fullReconciles = virtualStats.deltaReconciles = virtualStats.slotVisits = virtualStats.frameIndexes = 0; },
    hasStashed: function (k) { var r = virtualStore.get(k); return !!(r && r.stashed); },
    collapsedCount: function () { return virtualStore.size; }
  };
