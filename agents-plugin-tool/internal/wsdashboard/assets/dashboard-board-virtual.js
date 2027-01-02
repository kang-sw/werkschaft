  // Remember just the selection endpoints and the editor losing its caret.
  // selectionchange targets the document, including on release.
  var virtualSelectionKeys = new Set(), virtualLastEditor = null;
  function virtualSelectionChanged() {
    var sel = window.getSelection && window.getSelection(), touched = virtualSelectionKeys;
    virtualSelectionKeys = new Set();
    if (virtualLastEditor !== null) { touched.add(virtualLastEditor); virtualLastEditor = null; }
    virtualSelectionLive = !!(sel && !sel.isCollapsed);
    if (virtualSelectionLive) [sel.anchorNode, sel.focusNode].forEach(function (el) {
      var n = virtualTopicOf(el);
      if (n) { touched.add(topicKey(n)); virtualSelectionKeys.add(topicKey(n)); }
    });
    touched.forEach(function (k) {
      var st = virtualCountStamp.get(k);
      if (st) virtualMarkExemptDirty(st.ref.deref());
    });
  }
  if (doc.addEventListener) {
    doc.addEventListener("compositionstart", function (e) { virtualComposing = new WeakRef(e.target); virtualMarkExemptDirty(e.target); });
    doc.addEventListener("compositionend", function (e) { virtualComposing = null; virtualMarkExemptDirty(e.target); });
    ["focusin", "focusout", "input", "change", "selectionchange"].forEach(function (type) {
      doc.addEventListener(type, function (e) {
        if ((type === "input" || type === "selectionchange") && virtualTypingInLeased(e)) {
          // Skipped churn still invalidates the cache; the next probe re-reads.
          if (type === "selectionchange") virtualSelectionLive = true;
          return;
        }
        if (type === "selectionchange") { virtualSelectionChanged(); return; }
        var n = virtualTopicOf(e.target);
        if (n && type === "focusout") virtualLastEditor = topicKey(n);
        if (n) virtualMarkExemptDirty(n);
      });
    });
  }

  // Focus moves (focusin/focusout) and composition boundaries still refresh;
  // only caret/input churn inside an already focus-ime leased topic is skipped.
  function virtualTypingInLeased(e) {
    var act = doc.activeElement;
    if (!act || !(/^(INPUT|TEXTAREA)$/.test(act.tagName) || act.isContentEditable)) return false;
    var s = act.closest ? act.closest("section.topic[data-topic]") : null;
    if (!s || !virtualEditLeased.has(s)) return false;
    var t = e && e.target;
    return e.type !== "input" || !!(t && t.nodeType === 1 && s.contains(t));
  }
  function virtualMarkExemptDirty(n) {
    var s = virtualTopicOf(n);
    if (!s) return;
    if (virtualExemptSet.has(s)) virtualExemptDirty.add(s);
    var k = s.getAttribute("data-topic"), st = virtualCountStamp.get(k);
    if (st && st.ref.deref() === s && !virtualCountDirty.has(k)) {
      virtualCountDirty.add(k);
      virtualQueueCounts();
    }
  }
  function virtualIsItemExempt(it, node) {
    return !it || !it.isTopic || (node && node === virtualHydrating) || !!(it.docked || it.overviewLive || it.maximized || it.hasTerminal || it.hasActiveEdit || it.hasSelection || it.held);
  }
  function virtualHasActiveEdit(s) {
    if (!s) return false;
    if (virtualComposing && s.contains(virtualComposing.deref())) return true;
    var act = doc.activeElement;
    if (act && act !== s && s.contains && s.contains(act)) {
      var h = s.querySelector && s.querySelector(":scope > .tophead");
      if (!h || !h.contains(act) || /^(INPUT|TEXTAREA|SELECT)$/.test(act.tagName) || act.isContentEditable) return true;
    }
    if (!s.querySelectorAll) return false;
    var topic = s.getAttribute("data-topic"), popup = window.BoardPopupComposer && window.BoardPopupComposer.shared();
    if (popup && popup.isOpen() && popup.currentTarget().topic === topic) return true;
    if (window.WsTopicReply && window.WsTopicReply.isOpen() && window.WsTopicReply.activeTopic() === topic) return true;
    if (s.querySelector('.wb-treply[data-treply-open="1"], .wb-csr-conflict')) return true;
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
      if (f.wbNext || f.wbOut || (window.WsBoardSelection && window.WsBoardSelection.frameActive(f)) || f === doc.activeElement || (typeof mpend !== "undefined" && mpend && mpend.frame === f)) return true;
    }
    return false;
  }
  // Pure exemption flags: no counting and no ledger writes (cache-pressure path).
  function virtualDescribeFlags(n) {
    virtualStats.describes++;
    var k = topicKey(n);
    if (k === null) return { key: anchorId(n), isTopic: false };
    return {
      key: "t:" + k, isTopic: true, collapsed: n.hasAttribute("data-wb-virtual"), held: virtualTargets.has(k),
      docked: virtualDocked(n), overviewLive: virtualOverview(n),
      maximized: !!(n.hasAttribute("data-max") || n.hasAttribute("data-has-panel-max") || (n.querySelector && n.querySelector("[data-max]"))),
      hasTerminal: !!(n.querySelector && n.querySelector(".xterm, .tm-host")),
      hasActiveEdit: virtualHasActiveEdit(n), hasSelection: virtualHasHeldFrame(n) || virtualHasSelection(n)
    };
  }
  function virtualTopicOf(n) {
    if (!n) return null;
    var el = n.nodeType === 1 ? n : n.parentNode;
    if (el && el.closest) return el.closest("section.topic[data-topic]");
    for (; el && el.nodeType === 1; el = el.parentNode) {
      if (el.hasAttribute && el.hasAttribute("data-topic") && el.classList && el.classList.contains && el.classList.contains("topic")) return el;
    }
    return null;
  }
  // Only board and closed-page children are canvas slots. Clip a range to
  // those sibling runs, skipping card bodies and unrelated pages entirely.
  function virtualRangeCards(range, selected) {
    var board = region("board"), start = range.startContainer, end = range.endContainer;
    if (!board || !range.intersectsNode(board)) return;
    function boundary(box, node, offset, after) {
      if (node === box) return box.childNodes[offset] || null;
      if (!box.contains(node)) return after ? null : box.firstChild;
      while (node.parentNode !== box) node = node.parentNode;
      return after ? node.nextSibling : node;
    }
    function collect(box) {
      var stop = boundary(box, end, range.endOffset, true);
      for (var n = boundary(box, start, range.startOffset, false); n && n !== stop; n = n.nextSibling) {
        if (n.nodeType !== 1) continue;
        if (n.classList.contains("closed-page")) collect(n);
        else if (n.hasAttribute("data-topic")) selected.add(n);
      }
    }
    collect(board);
  }
  // Pre-loop snapshot for applyFree: resolves selection, active element,
  // composing, and held-frame topics once before iterating over cards.
  function virtualExemptSnapshot() {
    var sel = virtualLiveSelection();
    var selTopic = sel ? virtualTopicOf(sel.anchorNode) : null;
    var selFocusTopic = sel ? virtualTopicOf(sel.focusNode) : null;
    var selected = new Set();
    if (selTopic) selected.add(selTopic);
    if (selFocusTopic) selected.add(selFocusTopic);
    if (sel) {
      var count = sel.rangeCount;
      if (count > 1 || !selTopic || selTopic !== selFocusTopic) {
        for (var i = 0; i < count; i++) {
          var range = sel.getRangeAt(i);
          if (!range.collapsed) virtualRangeCards(range, selected);
        }
      }
    }
    if (window.WsBoardSelection) window.WsBoardSelection.collectFrameTopics(selected);
    var act = doc && doc.activeElement, editTopic = null;
    if (act) {
      var actTopic = virtualTopicOf(act);
      if (actTopic && act !== actTopic) {
        var h = actTopic.querySelector && actTopic.querySelector(":scope > .tophead");
        if (!h || !h.contains(act) || /^(INPUT|TEXTAREA|SELECT|IFRAME)$/.test(act.tagName) || act.isContentEditable) editTopic = actTopic;
      }
    }
    var compTopic = virtualTopicOf(virtualComposing && virtualComposing.deref());
    var heldTopic = typeof mpend !== "undefined" && mpend && mpend.frame ? virtualTopicOf(mpend.frame) : null;
    var popup = window.BoardPopupComposer && window.BoardPopupComposer.shared ? window.BoardPopupComposer.shared() : null;
    var popupKey = popup && popup.isOpen && popup.isOpen() ? popup.currentTarget().topic : null;
    var replyKey = window.WsTopicReply && window.WsTopicReply.isOpen && window.WsTopicReply.isOpen() ? window.WsTopicReply.activeTopic() : null;
    return {
      selTopic: selTopic || selFocusTopic,
      editTopic: editTopic || compTopic || heldTopic,
      isParked: function (card) {
        if (!card || (card.hasAttribute && card.hasAttribute("data-overview-placeholder"))) return false;
        if (!card.hasAttribute || !card.hasAttribute("data-topic")) return true;
        if (card === virtualHydrating || virtualExemptSet.has(card)) return true;
        if (selected.has(card) || card === editTopic || card === compTopic || card === heldTopic) return true;
        if (popupKey || replyKey) {
          var k = topicKey(card);
          if (k === popupKey || k === replyKey) return true;
        }
        if (card.hasAttribute("data-overview-live") || card.hasAttribute("data-max") || card.hasAttribute("data-has-panel-max")) return true;
        if (card.parentNode && card.parentNode.classList && card.parentNode.classList.contains && card.parentNode.classList.contains("overview-preview-stage")) return true;
        if (window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(card)) return true;
        if (!card.hasAttribute("data-wb-virtual") && card.querySelector && card.querySelector(".xterm, .tm-host")) return true;
        return false;
      }
    };
  }
  function virtualDescribeNode(n) {
    var d = virtualDescribeFlags(n);
    if (d.isTopic) virtualSyncLeases(n, d);
    return d;
  }
  function virtualIsSessionOpenedPanel(d) {
    if (!d) return false;
    var disc = typeof window !== "undefined" && window.wbHistory && window.wbHistory.disclosure;
    if (d.nodeType === 1 || typeof d.getAttribute === "function") {
      if (!(d.classList && d.classList.contains("entry-panel"))) return false;
      if (disc && typeof disc.keyOf === "function" && typeof disc.get === "function") {
        var dk = disc.keyOf(d);
        if (dk && disc.get(dk) === true) return true;
      }
      if (typeof openKey === "function" && typeof openState === "object" && openState) {
        var ok = openKey(d);
        if (ok && openState[ok] === true) return true;
      }
      return false;
    }
    var isRecPanel = typeof d.panel === "boolean" ? d.panel : !!((d.key && d.key.indexOf("entry:") === 0) || /^p[1-9][0-9]*$/.test(d.id || ""));
    if (!isRecPanel) return false;
    var rk = /^p[1-9][0-9]*$/.test(d.id || "") ? "panel:" + d.id : (d.key || "");
    if (!rk) return false;
    if (typeof openState === "object" && openState && openState["k:" + rk] === true) return true;
    if (disc && typeof disc.get === "function") {
      var scope = "";
      if (typeof doc !== "undefined" && doc && doc.documentElement && typeof doc.documentElement.getAttribute === "function") {
        scope = doc.documentElement.getAttribute("data-rid") || doc.documentElement.getAttribute("data-wb-reply") || "";
      }
      if (!scope && typeof rid === "string") scope = rid;
      if (scope ? disc.get(scope + "/" + rk) === true : disc.get(rk) === true) return true;
    }
    return false;
  }
  function virtualCaptureOpen(s) {
    if (!s || !s.querySelectorAll) return [];
    // A panel is a div.entry-panel; the board's disclosure helper reads it.
    var h = s.querySelector(":scope > .tophead"), out = [], ls = s.querySelectorAll("details, div.entry-panel[data-key]");
    for (var i = 0; i < ls.length; i++) {
      var d = ls[i];
      if (!h || !h.contains(d)) out.push({ key: d.getAttribute("data-key") || "", id: d.id || "", idx: out.length, open: d.tagName === "DETAILS" ? !!d.open : wbPanelApi().isOpen(d), panel: !!(d.classList && d.classList.contains("entry-panel")) });
    }
    return out;
  }
  function virtualRestoreOpen(s, saved, o) {
    if (!s || !saved || !saved.length || !s.querySelectorAll) return;
    var st = !!(o && o.stashed), h = s.querySelector(":scope > .tophead"), byK = Object.create(null), byI = Object.create(null), byX = Object.create(null);
    saved.forEach(function (x) { if (x.key) byK[x.key] = x.open; if (x.id) byI[x.id] = x.open; if (!x.key && !x.id) byX[x.idx] = x.open; });
    var w = typeof window !== "undefined" && window.wbHistory, disc = w && w.disclosure;
    var ls = s.querySelectorAll("details, div.entry-panel[data-key]"), bi = 0;
    for (var i = 0; i < ls.length; i++) {
      var d = ls[i]; if (h && h.contains(d)) continue;
      var k = d.getAttribute("data-key") || "", id = d.id || "", v = null;
      var sv = k && k in byK ? !!byK[k] : id && id in byI ? !!byI[id] : !st && !k && !id && bi in byX ? !!byX[bi] : null;
      var dk = disc && typeof disc.keyOf === "function" && typeof disc.get === "function" ? disc.keyOf(d) : null;
      var dv = dk ? disc.get(dk) : undefined;
      if (d.classList && d.classList.contains("entry-panel")) {
        if (w && typeof w.restorePanel === "function" && w.restorePanel(d)) { bi++; continue; }
        var ok = typeof openKey === "function" ? openKey(d) : null;
        var hasOpen = !!(ok && typeof openState === "object" && openState && Object.prototype.hasOwnProperty.call(openState, ok));
        var shut = typeof isPanel === "function" && isPanel(d) && typeof shutHas === "function" && typeof shutId === "function" && shutHas(shutId(d));
        if (hasOpen) v = !!openState[ok];
        else if (shut) v = false;
        else if (typeof dv === "boolean") v = dv;
        else if (!st || sv === true) v = sv;
      } else if (st && d.classList && d.classList.contains("system-run")) {
        v = typeof dv === "boolean" ? dv : null;
      } else {
        v = typeof dv === "boolean" ? dv : sv;
      }
      if (v !== null) {
        if (d.tagName === "DETAILS") {
          var next = !!v;
          if (d.open !== next) { d._wbProgToggle = { open: next }; d.open = next; }
        } else {
          wbPanelApi().setOpen(d, v);
        }
      }
      bi++;
    }
  }
  function virtualHasAskItem(n) {
    return !!(n && n.nodeType === 1 && ((n.getAttribute && n.getAttribute("data-open-asks") === "true") || (n.matches && n.matches(VIRTUAL_ASK_SEL)) || (n.querySelector && n.querySelector(VIRTUAL_ASK_SEL))));
  }
  // The client-only ask jump bar (.wb-pg-ui) stays beside the kept asks;
  // serializing it would hydrate an orphan clone its pager never owns. Its pager
  // may also add or drop it while collapsed, so segment indexes never count it.
  function virtualIsClientOnly(n) {
    return !!(n && n.nodeType === 1 && n.classList && n.classList.contains("wb-pg-ui"));
  }
  // Map insertion order is recency: collapse, stream stash and fetched stub install.
  // Protected and in-use bodies have a separate allowance from the idle LRU.
  var VIRTUAL_IDLE_BODIES = 20;
  function virtualStorePut(k, rec) {
    virtualStore.delete(k); virtualStore.set(k, rec);
    virtualReclaim(k);
  }
  function virtualJumpPending() {
    return !!(typeof boardJump === "function" && boardJump.attempt && boardJump.attempt.stubPending);
  }
  function virtualReclaim(inserted) {
    // Keep demand-loaded bodies findable through the synchronous jump retry.
    if (virtualStore.size <= VIRTUAL_IDLE_BODIES || virtualJumpPending()) return;
    var eligible = [];
    for (var pair of virtualStore) {
      var key = pair[0], r = pair[1], sec = virtualFindTopic(key);
      if (virtualLanding("t:" + key)) continue;
      var roots = (r.children || []).concat(r.stashed ? [r.stashed] : []);
      if (!sec || !sec.hasAttribute("data-wb-virtual") || virtualIsNearNode(sec) ||
          (typeof stubState !== "undefined" && stubState && (stubState.want.has(key) || stubState.mount.indexOf(sec) >= 0)) || virtualIsItemExempt(virtualDescribeFlags(sec), sec) || virtualHasAskItem(sec) ||
          roots.some(function (n) { return virtualHasAskItem(n) || (n.nodeType === 1 && (virtualHasActiveEdit(n) || virtualHasHeldFrame(n) || !!n.querySelector(".xterm, .tm-host, [data-max]"))); })) continue;
      eligible.push({ key: key, rec: r, sec: sec });
    }
    var excess = eligible.length - VIRTUAL_IDLE_BODIES;
    for (var candidate of eligible) {
      if (excess <= 0) break;
      if (candidate.key === inserted) continue;
      var key = candidate.key, r = candidate.rec, sec = candidate.sec;
      excess--;
      virtualEvict(key); boardBodyCache.delete(key);
      if (typeof boardJsonForget === "function") boardJsonForget(key);
    }
  }
  function virtualInstallStub(k, node, opts) {
    var liveSec = virtualFindTopic(k);
    if ((opts && opts.generation !== undefined && virtualGeneration() !== opts.generation) ||
        (opts && opts.revision && liveSec && liveSec.getAttribute("data-th") !== opts.revision)) return false;
    var html = opts && typeof opts.html === "string" ? opts.html : node && node.outerHTML;
    if (typeof html !== "string") return false;
    virtualDrainTransition(k);
    var meta = virtualEvictedMeta.get(k);
    virtualEvictedMeta.delete(k);
    var rec = virtualScalarMeta(k, [node], Object.assign({ scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null }, meta || {}), node);
    rec.hasStashed = true;
    virtualStorePut(k, rec);
    boardBodyCache.set(k, { html: html, isFullSection: true, revision: rec.revision, generation: rec.generation }, { owner: "topic:" + k });
    // An oversized body may be evicted by its own insertion. Leave it
    // demand-only so flow settlement cannot fetch the same revision forever.
    var dropped = virtualEvictedMeta.get(k);
    if (dropped && dropped.excluded) dropped.oversized = rec.revision;
    if (opts && opts.transitionNode && boardBodyCache.has(k)) {
      var transitionNode = opts.transitionNode;
      virtualTransitionNodes.set(k, transitionNode);
      if (boardLedger) boardLedger.beginTransition("board:stub:" + k, transitionNode);
      // Hydrate may be skipped or paused; the parsed node is only a same-frame
      // shortcut, so the next write phase drains it either way.
      if (typeof wsWritePhase === "function") wsWritePhase(function () {
        if (virtualTransitionNodes.get(k) === transitionNode) virtualDrainTransition(k);
      }, { owner: "board-virtual", key: "transition-drain:" + k });
    }
    return true;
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
    var desc = preDesc || virtualDescribeFlags(s);
    if (virtualIsItemExempt(desc, s)) return false;
    var h = s.querySelector && s.querySelector(":scope > .tophead"), k = topicKey(s);
    if (!h || k === null) return false;
    var snap = o && o.snapshot ? o.snapshot : virtualCaptureForCollapse(s, !!(o && o.cold), o && o.preScrollTop);
    if (typeof doc.createElement !== "function") return false;
    window.wbLatestLog?.cancel?.(s);
    if (typeof unmountFrames === "function") unmountFrames(s);
    // Cold excluded bodies have no recency yet. Beyond the idle allowance
    // go straight to the demand stub, without serializing, indexing or
    // scanning the entire cache once per discarded body.
    var discard = o && o.excluded && virtualStore.size >= VIRTUAL_IDLE_BODIES && !virtualJumpPending();
    var raw = vpSlice.call(s.childNodes || []), ch = [], segments = [], kept = 0;
    for (var i = 0; i < raw.length; i++) {
      var n = raw[i];
      if (virtualIsClientOnly(n)) continue;
      if (n === h || virtualHasAskItem(n) || (n.nodeType === 1 && (virtualHasActiveEdit(n) || virtualHasSelection(n)))) { kept++; continue; }
      ch.push(n);
      if (discard) continue;
      var html = n.nodeType === 3 ? String(n.textContent || "").replace(/&/g, "&amp;").replace(/</g, "&lt;") :
        n.nodeType === 8 ? "<!--" + String(n.data || "") + "-->" : null;
      if (html === null && (n.nodeType !== 1 || !("outerHTML" in n))) return false;
      segments.push({ html: html, beforeKeptIndex: kept });
    }
    if (!ch.length) return false;
    var rec = virtualScalarMeta(k, discard ? [] : ch, snap, s);
    if (o && o.excluded) rec.excluded = true;
    // A rolling write may have preceded the first board admission.
    var hosts = s.querySelectorAll(".wb-history"), ranges = [];
    for (var i = 0; i < ch.length; i++) {
      s.removeChild(ch[i]);
      if (window.wbHistory && typeof window.wbHistory.releasePending === "function") window.wbHistory.releasePending(ch[i]);
      // Serialize only after the detached history dropped its transient loading UI.
      if (!discard && segments[i].html === null) segments[i].html = ch[i].outerHTML;
    }
    for (var host of hosts) {
      if (s.contains(host)) continue;
      // Admission belongs exclusively to these segments. Recovery metadata
      // also survives pressure, fresh stubs and stream stashes, so cannot own it.
      if (!discard && host._wbRangeSettled) ranges.push([host.getAttribute("data-history"), host._wbRangeSettled]);
      if (!boardLedger || !host._wbRollingOwner) continue;
      if (o && o.excluded) o.excluded.sweep = true;
      if (boardLedger.surfaceItemNodes("whiteboard", host._wbRollingOwner))
        boardLedger.deleteSurfaceItemNodes("whiteboard", host._wbRollingOwner);
    }
    vpInvVirtual(k);
    virtualHoldHeight(s);
    if (typeof boardJsonForget === "function") boardJsonForget(k);
    s.setAttribute("data-wb-virtual", "1");
    virtualSyncLeases(s, desc);
    if (discard) {
      virtualStore.delete(k); boardBodyCache.delete(k);
      rec.hash = rec.revision;
      virtualEvictedMeta.set(k, rec);
      s.setAttribute("data-wb-stub", "1");
      if (Array.isArray(rec.history) && rec.history.some(function (h) { return h.evicted && h.evicted.length; })) virtualForgetHistory(k);
    } else {
      virtualEvictedMeta.delete(k);
      virtualStorePut(k, rec);
      boardBodyCache.set(k, { segments: segments, ranges: ranges, isFullSection: false, revision: rec.revision, generation: rec.generation }, { owner: "topic:" + k });
    }
    s.removeAttribute("data-wb-pending-frame");
    if (s.getAttribute("data-wb-offwindow") === "parked") BoardViewportDOM.hide(s, false);
    if (!(o && o.batch) && window.wbRail && typeof window.wbRail.prune === "function") window.wbRail.prune();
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
    if (live.hasAttribute("data-wb-stub") && typeof stubForget === "function" &&
        (!inc.hasAttribute("data-wb-stub") || live.getAttribute("data-th") !== inc.getAttribute("data-th"))) stubForget(topicKey(live));
    var keep = ["overview-here", "flash", "wb-stuck"].filter(function (c) { return live.classList && live.classList.contains(c); });
    live.className = inc.className;
    keep.forEach(function (c) { if (live.classList) live.classList.add(c); });
    vpSlice.call(live.attributes || []).forEach(function (a) { if (a.name !== "class" && !VIRTUAL_KEEP_ATTRS[a.name] && !inc.hasAttribute(a.name)) live.removeAttribute(a.name); });
    vpSlice.call(inc.attributes || []).forEach(function (a) { if (a.name !== "class" && !VIRTUAL_KEEP_ATTRS[a.name] && live.getAttribute(a.name) !== a.value) live.setAttribute(a.name, a.value); });
  }
  function virtualExcluded(s) { return s.hidden || s.hasAttribute("data-state-filtered"); }
  function virtualIsNearNode(s, slots) {
    if (!s) return true;
    if (virtualExcluded(s)) return false;
    var tight = typeof slots === "number";
    if (BoardViewport.free()) return BoardViewport.isNear(s, tight ? slots : undefined) || (!tight && virtualIsItemExempt(virtualDescribeFlags(s)));
    var list = typeof anchorCards === "function" ? anchorCards() : [];
    var idx = anchorCache && anchorCache.indexByNode ? anchorCache.indexByNode.get(s) : list.indexOf(s);
    if (idx === undefined || idx < 0) return true;
    var cur = typeof anchorCurrent === "function" ? (anchorCurrent() || list[0] || null) : (list[0] || null);
    var ci = cur ? (anchorCache && anchorCache.indexByNode ? anchorCache.indexByNode.get(cur) : list.indexOf(cur)) : 0;
    if (ci === undefined || ci < 0) ci = 0;
    if (Math.abs(idx - ci) <= (tight ? Math.max(0, slots) : virtualNearSlots)) return true;
    return !tight && !!anchorSized.bounded && virtualIsItemExempt(virtualDescribeFlags(s));
  }
  function virtualForgetClosedMeta(rec) {
    if (!rec) return;
    var disc = typeof window !== "undefined" && window.wbHistory && window.wbHistory.disclosure;
    var scope = "";
    if (disc && (typeof disc.deleteMany === "function" || typeof disc.delete === "function")) {
      if (typeof doc !== "undefined" && doc && doc.documentElement && typeof doc.documentElement.getAttribute === "function") {
        scope = doc.documentElement.getAttribute("data-rid") || doc.documentElement.getAttribute("data-wb-reply") || "";
      }
      if (!scope && typeof rid === "string") scope = rid;
    }
    var discKeys = [], seenKeys = Object.create(null);
    function collectKey(rawKey) {
      if (!rawKey) return;
      if (typeof openState === "object" && openState) delete openState["k:" + rawKey];
      var full = scope ? scope + "/" + rawKey : rawKey;
      if (!seenKeys[full]) { seenKeys[full] = true; discKeys.push(full); }
    }
    function collectFromNode(root) {
      if (!root || root.nodeType !== 1) return;
      if (root.tagName === "DETAILS" && root.hasAttribute && root.hasAttribute("data-key") && !(root.classList && root.classList.contains("entry-panel"))) {
        collectKey(root.getAttribute("data-key"));
      }
      if (typeof q === "function") {
        q("details[data-key]", root).forEach(function (d) {
          if (d && d.tagName === "DETAILS" && !(d.classList && d.classList.contains("entry-panel"))) {
            collectKey(d.getAttribute("data-key"));
          }
        });
      }
    }
    if (rec.stashed) collectFromNode(rec.stashed);
    if (rec.children) rec.children.forEach(collectFromNode);
    function dropNonPanel(list) {
      if (!Array.isArray(list)) return;
      list.forEach(function (x) {
        if (!x || !x.key) return;
        var isRecPanel = typeof x.panel === "boolean" ? x.panel : !!((x.key.indexOf("entry:") === 0) || /^p[1-9][0-9]*$/.test(x.id || ""));
        if (!isRecPanel) collectKey(x.key);
      });
    }
    dropNonPanel(rec.openDetails);
    dropNonPanel(rec.disclosureState);
    if (discKeys.length && disc) {
      if (typeof disc.deleteMany === "function") disc.deleteMany(discKeys);
      else if (typeof disc.delete === "function") discKeys.forEach(function (k) { disc.delete(k); });
    }
  }
  // The JSON patcher has proved every non-header branch unchanged. Preserve
  // serialized history (including expanded ranges) and the live placeholder.
  function virtualStashHeader(live, inc) {
    var k = topicKey(live), prior = live.getAttribute("data-th"), revision = inc.getAttribute("data-th");
    var rec = virtualStore.get(k) || virtualEvictedMeta.get(k), cached = boardBodyCache.get(k);
    var head = live.querySelector(":scope > .tophead"), incoming = inc.querySelector(":scope > .tophead");
    if (!head || !incoming || !prior || !revision || k === null || k !== topicKey(inc) ||
        !live.hasAttribute("data-wb-virtual") ||
        (rec && (rec.revision !== prior || rec.generation !== virtualGeneration())) ||
        (cached && (!rec || cached.revision !== prior || cached.generation !== rec.generation))) return false;
    virtualDrainTransition(k);
    var closed = !!(live.classList && !live.classList.contains("closed") && inc.classList && inc.classList.contains("closed"));
    if (closed) {
      if (typeof forgetOpen === "function") { forgetOpen(live); forgetOpen(inc); }
      if (rec) {
        if (typeof virtualForgetClosedMeta === "function") {
          virtualForgetClosedMeta(rec);
        } else if (typeof forgetOpen === "function") {
          if (rec.stashed) forgetOpen(rec.stashed);
          if (rec.children) rec.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
        }
        if (Array.isArray(rec.openDetails)) {
          var keptH = rec.openDetails.filter(function (x) { return x && x.open && virtualIsSessionOpenedPanel(x); });
          rec.openDetails = keptH.length ? keptH : null;
        }
        if (Array.isArray(rec.disclosureState)) {
          var keptD = rec.disclosureState.filter(function (x) { return x && x.open && virtualIsSessionOpenedPanel(x); });
          rec.disclosureState = keptD.length ? keptD : null;
        }
      }
    }
    if (rec) {
      rec.revision = revision;
      if (rec.hash === prior) rec.hash = revision;
      if (rec.oversized === prior) rec.oversized = revision;
    }
    if (cached) {
      var body = Object.assign({}, cached, { revision: revision });
      // A full-section stash also serves offscreen search. Refresh its
      // canonical string without parsing or materializing a detached body.
      if (body.isFullSection) body.html = boardJsonCtrl.assembleTopic(k);
      // The history epoch, route and incarnation still own admission. Only
      // advance the exact old topic suffix on ranges in these same segments.
      if (body.ranges) body.ranges = body.ranges.map(function (pair) {
        var binding = pair[1];
        return typeof binding === "string" && binding.endsWith("\n" + prior) ?
          [pair[0], binding.slice(0, -prior.length) + revision] : pair;
      });
      boardBodyCache.set(k, body, { owner: "topic:" + k });
    }
    // Carry only server attributes. Height, filter state and rail offsets
    // belong to the live placeholder and must survive this write.
    ["style", "hidden", "data-wb-stub", "data-wb-fold-owner"].forEach(function (name) {
      if (live.hasAttribute(name)) inc.setAttribute(name, live.getAttribute(name));
    });
    virtualSyncAttrs(live, inc);
    if (head.hasAttribute("style")) incoming.setAttribute("style", head.getAttribute("style"));
    virtualSyncAttrs(head, incoming);
    head.replaceChildren.apply(head, vpSlice.call(incoming.childNodes));
    if (window.WsCards) window.WsCards.decorate(live);
    vpBindSec(head);
    fmtTimes(head);
    vpInvVirtual(k);
    return true;
  }
  function virtualStashUpdate(live, inc, headerOnly) {
    if (headerOnly) return virtualStashHeader(live, inc);
    if (!inc || typeof inc.outerHTML !== "string") return false;
    if (!live || !inc || !live.hasAttribute("data-wb-virtual") || !anchorSized.bounded || virtualIsNearNode(live)) return false;
    var k = topicKey(live); if (k === null) return false;
    virtualDrainTransition(k);
    var closed = !!(live.classList && !live.classList.contains("closed") && inc.classList && inc.classList.contains("closed"));
    var rec = virtualStore.get(k) || virtualEvictedMeta.get(k) || { children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: null };
    if (closed) {
      if (typeof forgetOpen === "function") { forgetOpen(live); forgetOpen(inc); }
      if (typeof virtualForgetClosedMeta === "function") {
        virtualForgetClosedMeta(rec);
      } else if (typeof forgetOpen === "function") {
        if (rec.stashed) forgetOpen(rec.stashed);
        if (rec.children) rec.children.forEach(function (c) { if (c && c.nodeType === 1) forgetOpen(c); });
      }
      var kept = Array.isArray(rec.openDetails) ? rec.openDetails.filter(function (x) { return x && x.open && virtualIsSessionOpenedPanel(x); }) : [];
      rec.openDetails = kept.length ? kept : null;
      if (Array.isArray(rec.disclosureState)) {
        var keptDS = rec.disclosureState.filter(function (x) { return x && x.open && virtualIsSessionOpenedPanel(x); });
        rec.disclosureState = keptDS.length ? keptDS : null;
      }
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
    rec = virtualScalarMeta(k, [inc], rec, inc); rec.hasStashed = true;
    virtualEvictedMeta.delete(k); live.removeAttribute("data-wb-stub");
    virtualRefreshTopic(live);
    virtualStorePut(k, rec);
    boardBodyCache.set(k, { html: inc.outerHTML, isFullSection: true, revision: rec.revision, generation: rec.generation }, { owner: "topic:" + k });
    vpInvVirtual(k);
    return true;
  }
