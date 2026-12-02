  // --- board card anchor & Designated-Y free-canvas virtual scroll ------------
  // The Main Board (#bcol) scrolls natively over a bounded free-canvas runway
  // (#r-board, position: relative) with only an active window of cards around
  // the current anchor positioned at absolute Y coordinates (radiating downward
  // below the anchor and upward above it). Cards keep their natural variable
  // heights and sticky headers; off-window ordinary topics take
  // data-wb-offwindow="hidden" + body eviction while exempt live cards park at
  // data-wb-offwindow="parked" + inert (never display: none).
  // The shell's &anchor= (window hint, shell.js src) is no part of the key.
  var ANCHOR_STORE = "ws.dashboard.board-card." + location.pathname + location.search.replace(/&anchor=[^&]*/, "");
  var ANCHOR_BOT = 6, ANCHOR_CARD_GAP_EXTRA = 12;
  var FREE_RUNWAY_MID = 50000;
  var FREE_RUNWAY_HEIGHT = 2 * FREE_RUNWAY_MID;
  var FREE_RUNWAY_MARGIN = 10000;
  var FREE_IDLE_RECENTER_MS = 150;
  var FREE_BASE_WINDOW = 3;
  var FREE_MAX_WINDOW = 8, FREE_EVICT_MARGIN = 4;
  var FREE_VIEWPORT_COVERAGE = 1.5;
  var FREE_CARD_GAP = 16;
  var FREE_FALLBACK_H = 320;
  var FREE_RESIZE_EPS = 0.5;
  var FREE_BOT_PAD = 48;
  var FREE_PIN_MS = 1500;
  var anchorKey = null, anchorSized = { w: 0, h: 0, bar: 0, reply: 0, padTop: 0, inset: 0, bounded: false };
  var anchorLast = null, anchorRO = null, anchorMO = null, anchorBoardMO = null, anchorFaceEl = null, anchorReplyEl = null, anchorCache = null;
  var anchorCap0 = null, anchorCapR0 = null, anchorCap1 = null, anchorBotNodes = [], anchorLastNode = null;
  var anchorProg = null, anchorProgSeq = 0, anchorUserScroll = 0;
  var freeActive = false, freeSuspended = false;
  var freeWinStart = 0, freeWinEnd = -1, freeAnchorIdx = 0;
  // Heights outlive an evicted frame in the shell (dashboard-session-view.js).
  var freePos = new Map(), freeLaidH = new Map(), freeHeightCache = typeof boardHeightCache === "function" ? boardHeightCache() : new Map();
  var freeCardRO = null, freeObserved = new Set(), freeParkedByUs = new WeakSet(), freeDeferredCollapse = new Set();
  var freeScrollRaf = 0, freeStageRaf = 0, freeIdleTimer = 0, freeJump = null, freeStagePending = false, freeTopRebasePending = false, freeScrollGen = 0, freeLastScrollTop = 0, freeLastShift = 0, freePendingScrollEnd = false, freeStageWant = 0;
  var freePin = null, freePinTimer = 0, freePinRaf = 0;

  // --- windowed O(1) topic body virtualization --------------------------------
  // Far section.topic bodies outside the active free-canvas window (or
  // ±virtualNearSlots when reconciled standalone) are detached into memory
  // while keeping their outer shell and .tophead mounted (intact Overview
  // tiles & #bdial). Strict exemptions: .bcard widgets, #bgal-docked panes,
  // Overview Quick Look previewed panels, maximized panels, .xterm/.tm-host
  // PTYs, and topics with active focus/edits/selection are never evicted.
  var VIRTUAL_NEAR_DEFAULT = 2;
  var virtualNearSlots = VIRTUAL_NEAR_DEFAULT;
  var virtualStore = new Map();
  var virtualNearSet = new Set();
  var virtualExemptSet = new Set();
  var virtualExemptDirty = new Set();
  var virtualInitialized = false;
  var virtualLastBounded = null;
  var virtualLastNearSlots = VIRTUAL_NEAR_DEFAULT;
  var virtualStats = { describes: 0, prunes: 0, fullReconciles: 0, deltaReconciles: 0, slotVisits: 0, frameIndexes: 0 };

  function virtualMarkExemptDirty(node) {
    if (!node || !virtualExemptSet.size) return;
    var sec = node.nodeType === 1 && node.matches && node.matches("section.topic[data-topic]")
      ? node
      : (node.closest ? node.closest("section.topic[data-topic]") : null);
    if (sec && virtualExemptSet.has(sec)) virtualExemptDirty.add(sec);
  }
  var VIRTUAL_ASK_SEL = '.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])';
  var VIRTUAL_KEEP_ATTRS = {
    "data-wb-virtual": true, "data-wb-offwindow": true, "data-current": true, "data-anchor-cap": true,
    "data-anchor-bot": true, "data-anchor-last": true, "data-state-filtered": true,
    "data-size": true, "tabindex": true, "data-overview-live": true,
    "data-max": true, "data-has-panel-max": true
  };

  function virtualIsItemExempt(it) {
    if (!it || !it.isTopic) return true;
    return !!(it.docked || it.overviewLive || it.maximized || it.hasTerminal || it.hasActiveEdit || it.hasSelection);
  }

  // Pure planner: returns per-slot action ("exempt" | "hydrate" | "collapse" |
  // "keep" | "keep-collapsed") for deterministic unit testing without DOM.
  function planBoardVirtualWindow(items, activeIdx, opts) {
    var cfg = opts || {};
    var near = typeof cfg.nearSlots === "number" && cfg.nearSlots >= 0 ? cfg.nearSlots : virtualNearSlots;
    var enabled = cfg.enabled !== false;
    var scrubbing = !!cfg.scrubbing;
    if (!Array.isArray(items) || !items.length) return { skip: false, actions: [] };
    if (scrubbing) return { skip: true, actions: [] };
    var cur = typeof activeIdx === "number" && activeIdx >= 0 && activeIdx < items.length ? activeIdx : 0;
    var actions = items.map(function (it, idx) {
      if (!it || !it.isTopic) return { index: idx, key: it && it.key || null, action: "exempt" };
      if (!enabled) return { index: idx, key: it.key, action: it.collapsed ? "hydrate" : "keep" };
      var inWindow = Math.abs(idx - cur) <= near;
      if (inWindow || virtualIsItemExempt(it)) {
        return { index: idx, key: it.key, action: it.collapsed ? "hydrate" : "keep" };
      }
      return { index: idx, key: it.key, action: it.collapsed ? "keep-collapsed" : "collapse" };
    });
    return { skip: false, actions: actions };
  }

  function virtualHasActiveEdit(sec) {
    if (!sec) return false;
    var act = doc.activeElement;
    if (act && act !== sec && sec.contains && sec.contains(act)) {
      var head = sec.querySelector && sec.querySelector(":scope > .tophead");
      if (!head || !head.contains(act)) return true;
      var tag = act.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || act.isContentEditable) return true;
    }
    if (sec.querySelectorAll) {
      var tnotes = sec.querySelectorAll(".tnote[data-topic]");
      for (var t = 0; t < tnotes.length; t++) {
        var tn = tnotes[t];
        if (!tn.hidden || (tn.value && String(tn.value).trim())) return true;
      }
      var fields = sec.querySelectorAll("textarea, input[type='text'], input[type='search'], input:not([type])");
      for (var i = 0; i < fields.length; i++) {
        var f = fields[i];
        if (f.closest && f.closest(".tophead")) continue;
        if (f.value && String(f.value).trim()) return true;
      }
      if (sec.querySelector('.opt[data-opt][aria-pressed="true"], label.ack > input:checked, label.ck > input:checked, [data-no]')) return true;
    }
    return false;
  }

  function virtualHasHeldFrame(sec) {
    if (!sec || !sec.querySelectorAll) return false;
    var frames = sec.querySelectorAll("iframe.doc-frame");
    for (var i = 0; i < frames.length; i++) {
      var f = frames[i];
      if (f.wbNext || f.wbOut || f.wbHoldSelection || f === doc.activeElement || (typeof mpend !== "undefined" && mpend && mpend.frame === f)) return true;
    }
    return false;
  }

  function virtualDescribeNode(n) {
    virtualStats.describes++;
    var k = topicKey(n);
    if (k === null) return { key: anchorId(n), isTopic: false };
    var docked = !!(window.WsCards && window.WsCards.isDocked && window.WsCards.isDocked(n));
    var overviewLive = !!(n.hasAttribute("data-overview-live") || (n.closest && n.closest(".overview-preview-stage")));
    var maximized = !!(n.hasAttribute("data-max") || n.hasAttribute("data-has-panel-max") || (n.querySelector && n.querySelector("[data-max]")));
    var hasTerminal = !!(n.querySelector && n.querySelector(".xterm, .tm-host"));
    return {
      key: "t:" + k,
      isTopic: true,
      collapsed: n.hasAttribute("data-wb-virtual"),
      docked: docked,
      overviewLive: overviewLive,
      maximized: maximized,
      hasTerminal: hasTerminal,
      hasActiveEdit: virtualHasActiveEdit(n),
      hasSelection: virtualHasHeldFrame(n)
    };
  }

  function virtualCaptureOpen(sec) {
    if (!sec || !sec.querySelectorAll) return [];
    var head = sec.querySelector(":scope > .tophead");
    var out = [], list = sec.querySelectorAll("details");
    for (var i = 0; i < list.length; i++) {
      var d = list[i];
      if (head && head.contains(d)) continue;
      out.push({ key: d.getAttribute("data-key") || "", id: d.id || "", idx: out.length, open: !!d.open });
    }
    return out;
  }

  function virtualRestoreOpen(sec, saved, opts) {
    if (!sec || !saved || !saved.length || !sec.querySelectorAll) return;
    var stashed = !!(opts && opts.stashed);
    var head = sec.querySelector(":scope > .tophead");
    var byKey = Object.create(null), byId = Object.create(null), byIdx = Object.create(null);
    saved.forEach(function (s) {
      if (s.key) byKey[s.key] = s.open;
      else if (s.id) byId[s.id] = s.open;
      else byIdx[s.idx] = s.open;
    });
    var list = sec.querySelectorAll("details"), bodyIdx = 0;
    for (var i = 0; i < list.length; i++) {
      var d = list[i];
      if (head && head.contains(d)) continue;
      if (stashed && d.classList && (d.classList.contains("entry-panel") || d.classList.contains("system-run"))) {
        bodyIdx++;
        continue;
      }
      var k = d.getAttribute("data-key") || "", id = d.id || "";
      if (k && Object.prototype.hasOwnProperty.call(byKey, k)) d.open = !!byKey[k];
      else if (id && Object.prototype.hasOwnProperty.call(byId, id)) d.open = !!byId[id];
      else if (!stashed && !k && !id && Object.prototype.hasOwnProperty.call(byIdx, bodyIdx)) d.open = !!byIdx[bodyIdx];
      bodyIdx++;
    }
  }

  function virtualHasAskItem(node) {
    if (!node || node.nodeType !== 1) return false;
    if (node.matches && node.matches(VIRTUAL_ASK_SEL)) return true;
    return !!(node.querySelector && node.querySelector(VIRTUAL_ASK_SEL));
  }

  function virtualCaptureForCollapse(sec, cold, preScrollTop) {
    return {
      scrollTop: cold ? 0 : (typeof preScrollTop === "number" ? preScrollTop : (sec.scrollTop || 0)),
      history: window.wbHistory && window.wbHistory.capture ? window.wbHistory.capture(sec) : null,
      answers: typeof readAnswers === "function" ? readAnswers(sec) : null,
      frameH: typeof frameHeights === "function" ? frameHeights(sec) : null,
      openDetails: virtualCaptureOpen(sec)
    };
  }

  function virtualCollapse(sec, preDesc, opts) {
    if (!sec || sec.nodeType !== 1 || !sec.hasAttribute("data-topic") || sec.hasAttribute("data-wb-virtual")) return false;
    if (virtualIsItemExempt(preDesc || virtualDescribeNode(sec))) return false;
    var head = sec.querySelector && sec.querySelector(":scope > .tophead");
    if (!head) return false;
    var k = topicKey(sec);
    if (k === null) return false;
    // Capture scrollTop and state before unmountFrames/DOM detachment so a
    // collapse never interleaves DOM writes with a forced scrollTop reflow.
    var preScrollTop = opts && typeof opts.preScrollTop === "number" ? opts.preScrollTop : undefined;
    var snap = opts && opts.snapshot ? opts.snapshot : virtualCaptureForCollapse(sec, !!(opts && opts.cold), preScrollTop);
    if (typeof unmountFrames === "function") unmountFrames(sec);
    var raw = Array.prototype.slice.call(sec.childNodes || []);
    var children = [], detached = 0;
    for (var i = 0; i < raw.length; i++) {
      var c = raw[i];
      if (c === head) continue;
      children.push(c);
      if (!virtualHasAskItem(c)) {
        sec.removeChild(c);
        detached++;
      }
    }
    if (!detached) return false;
    virtualStore.set(k, {
      children: children,
      scrollTop: snap.scrollTop,
      history: snap.history,
      answers: snap.answers,
      frameH: snap.frameH,
      openDetails: snap.openDetails,
      stashed: null
    });
    if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k);
    sec.setAttribute("data-wb-virtual", "1");
    return true;
  }

  function virtualSyncAttrs(liveSec, incomingSec) {
    var keepClasses = ["overview-here", "flash", "wb-stuck"];
    var preserved = keepClasses.filter(function (c) { return liveSec.classList && liveSec.classList.contains(c); });
    liveSec.className = incomingSec.className;
    preserved.forEach(function (c) { if (liveSec.classList) liveSec.classList.add(c); });
    Array.prototype.slice.call(liveSec.attributes || []).forEach(function (a) {
      if (a.name === "class" || VIRTUAL_KEEP_ATTRS[a.name]) return;
      if (!incomingSec.hasAttribute(a.name)) liveSec.removeAttribute(a.name);
    });
    Array.prototype.slice.call(incomingSec.attributes || []).forEach(function (a) {
      if (a.name === "class" || VIRTUAL_KEEP_ATTRS[a.name]) return;
      if (liveSec.getAttribute(a.name) !== a.value) liveSec.setAttribute(a.name, a.value);
    });
  }

  // virtualIsNearNode(sec[, slots]): sec stands within the anchor's near
  // window. An unbounded or never-measured #bcol (hidden at a session switch)
  // reports no box, so it counts the anchor plus a small window only, never
  // every topic. slots narrows the test to anchor +-slots (frameNear).
  function virtualIsNearNode(sec, slots) {
    if (!sec) return true;
    var tight = typeof slots === "number", scrubbing = typeof dialScrubbing !== "undefined" && !!dialScrubbing;
    if (!tight && !scrubbing && virtualNearSet.has(sec)) return true;
    var list = anchorCards();
    if (!list.length) return true;
    var idx = anchorCache && anchorCache.indexByNode.has(sec) ? anchorCache.indexByNode.get(sec) : list.indexOf(sec);
    if (idx < 0) return true;
    var cur = anchorCurrent() || list[0];
    var curIdx = cur && anchorCache && anchorCache.indexByNode.has(cur) ? anchorCache.indexByNode.get(cur) : (cur ? list.indexOf(cur) : 0);
    if (curIdx < 0) curIdx = 0;
    var span = tight ? slots : (anchorSized.bounded ? virtualNearSlots : Math.min(virtualNearSlots, 2));
    if (Math.abs(idx - curIdx) <= span) return true;
    return !tight && anchorSized.bounded && virtualIsItemExempt(virtualDescribeNode(sec));
  }

  function virtualStashUpdate(liveSec, incomingSec) {
    if (!liveSec || !incomingSec || !liveSec.hasAttribute("data-wb-virtual")) return false;
    if (!anchorSized.bounded || virtualIsNearNode(liveSec)) return false;
    var k = topicKey(liveSec);
    if (k === null) return false;
    var newlyClosed = !!(liveSec.classList && !liveSec.classList.contains("closed") && incomingSec.classList && incomingSec.classList.contains("closed"));
    var rec = virtualStore.get(k) || {
      children: null, scrollTop: 0, history: null, answers: null, frameH: null, openDetails: null, stashed: null
    };
    if (newlyClosed) {
      if (typeof forgetOpen === "function") {
        forgetOpen(liveSec);
        forgetOpen(incomingSec);
        if (rec.stashed) forgetOpen(rec.stashed);
        if (rec.children) {
          for (var fi = 0; fi < rec.children.length; fi++) {
            if (rec.children[fi] && rec.children[fi].nodeType === 1) forgetOpen(rec.children[fi]);
          }
        }
      }
      rec.openDetails = null;
    }
    var oldHead = liveSec.querySelector && liveSec.querySelector(":scope > .tophead");
    var headAnswers = oldHead && typeof readAnswers === "function" ? readAnswers(oldHead) : null;
    virtualSyncAttrs(liveSec, incomingSec);
    var newHead = incomingSec.querySelector && incomingSec.querySelector(":scope > .tophead");
    if (oldHead && newHead) {
      liveSec.replaceChild(newHead.cloneNode(true), oldHead);
      if (headAnswers && Object.keys(headAnswers).length) {
        if (typeof writeAnswers === "function") writeAnswers(liveSec, headAnswers);
        if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(liveSec);
        if (window.wbBindBoard) window.wbBindBoard(liveSec);
        else if (window.wbForm) window.wbForm();
      }
    }
    // Refresh any kept open-ask child without mounting heavy body parts.
    Array.prototype.slice.call(liveSec.childNodes || []).forEach(function (c) {
      if (c !== liveSec.querySelector(":scope > .tophead")) liveSec.removeChild(c);
    });
    Array.prototype.slice.call(incomingSec.childNodes || []).forEach(function (c) {
      if (c !== newHead && virtualHasAskItem(c)) liveSec.appendChild(c.cloneNode(true));
    });
    if (typeof fmtTimes === "function") fmtTimes(liveSec);
    rec.stashed = incomingSec.cloneNode(true);
    rec.children = null;
    virtualStore.set(k, rec);
    if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k);
    return true;
  }

  function virtualTakeCollapsed(k) {
    if (k === null || k === undefined) return null;
    var rec = virtualStore.get(k) || null;
    virtualStore.delete(k);
    if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k);
    return rec;
  }

  function virtualDropCollapsed(k) {
    if (k !== null && k !== undefined) {
      virtualStore.delete(k);
      if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k);
    }
  }

  function virtualHydrate(sec, opts) {
    if (typeof sec === "string") sec = virtualFindTopic(sec);
    if (!sec || !sec.hasAttribute || !sec.hasAttribute("data-wb-virtual")) return false;
    var k = topicKey(sec);
    // A stub's body is still on the server (dashboard-board-stub.js): it
    // stays collapsed until its body arrives, which mounts it.
    if (sec.hasAttribute("data-wb-stub") && (k === null || !virtualStore.has(k))) {
      if (typeof boardStubWant === "function") boardStubWant(sec);
      return false;
    }
    var update = typeof BoardScroll !== "undefined" && !BoardScroll.applying() ? BoardScroll.beginUpdate("hydrate") : null;
    try {
    var rec = k !== null ? virtualStore.get(k) : null;
    sec.removeAttribute("data-wb-virtual");
    if (k !== null) {
      virtualStore.delete(k);
      if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k);
    }
    if (!virtualNearSet.has(sec)) virtualExemptSet.add(sec);
    if (!rec) return false;
    var immediate = !!(opts && opts.immediate);
    var head = sec.querySelector && sec.querySelector(":scope > .tophead");
    if (rec.stashed) {
      Array.prototype.slice.call(sec.childNodes || []).forEach(function (c) {
        if (c !== head) sec.removeChild(c);
      });
      var stashedHead = rec.stashed.querySelector && rec.stashed.querySelector(":scope > .tophead");
      Array.prototype.slice.call(rec.stashed.childNodes || []).forEach(function (c) {
        if (c !== stashedHead) sec.appendChild(c);
      });
      if (window.wbHistory) {
        window.wbHistory.init(sec);
        if (rec.history) window.wbHistory.restore(sec, rec.history);
      }
      if (typeof watchBoard === "function") watchBoard(sec);
      if (typeof bandBoard === "function") bandBoard(sec);
      virtualRestoreOpen(sec, rec.openDetails, { stashed: true });
      if (typeof restoreOpen === "function") restoreOpen(sec);
      if (typeof fmtTimes === "function") fmtTimes(sec);
      if (typeof sweepOutImgs === "function") sweepOutImgs(sec);
      if (rec.frameH && typeof setFrameHeights === "function") setFrameHeights(sec, rec.frameH);
      if (immediate && typeof mountFrames === "function") mountFrames(sec);
      else if (typeof mountFramesPaced === "function") mountFramesPaced(sec);
      if (rec.answers && typeof writeAnswers === "function") writeAnswers(sec, rec.answers);
      if (window.WsCards && window.WsCards.decorate) window.WsCards.decorate(sec);
      if (typeof indexFrames === "function") indexFrames(sec);
      if (window.wbBindBoard) window.wbBindBoard(sec);
      else if (window.wbForm) window.wbForm();
      if (typeof bindCapsuleNotes === "function") bindCapsuleNotes(sec);
      if (typeof mermaid === "function") mermaid([sec]);
      if (typeof math === "function") math([sec]);
      if (typeof applySent === "function") applySent(true, sec);
    } else if (rec.children) {
      for (var i = 0; i < rec.children.length; i++) sec.appendChild(rec.children[i]);
      virtualRestoreOpen(sec, rec.openDetails);
      if (typeof bandBoard === "function") bandBoard(sec);
      if (immediate && typeof mountFrames === "function") mountFrames(sec);
      else if (typeof mountFramesPaced === "function") mountFramesPaced(sec);
      if (typeof indexFrames === "function") indexFrames(sec);
    }
    if (rec.scrollTop) sec.scrollTop = rec.scrollTop;
    if (update) BoardScroll.applyGeometryDelta("hydrate", { layout: true });
    return true;
    } finally { if (update) BoardScroll.commitUpdate(update); }
  }

  function virtualNodeContainsId(node, id) {
    if (!node || (node.nodeType !== 1 && node.nodeType !== 11)) return false;
    if (node.nodeType === 1 && node.id === id) return true;
    var esc = window.CSS && window.CSS.escape ? window.CSS.escape(id) : String(id).replace(/["\\]/g, "\\$&");
    if (node.querySelector && node.querySelector("#" + esc)) return true;
    if (node.querySelectorAll) {
      var tpls = node.querySelectorAll("template");
      for (var i = 0; i < tpls.length; i++) {
        if (tpls[i].content && virtualNodeContainsId(tpls[i].content, id)) return true;
      }
    }
    return false;
  }

  function virtualNodeHasLazyGap(node) {
    if (!node || (node.nodeType !== 1 && node.nodeType !== 11)) return false;
    if (node.nodeType === 1 && node.hasAttribute && node.hasAttribute("data-lazy")) return true;
    return !!(node.querySelector && node.querySelector("[data-lazy]"));
  }

  function virtualFindTopic(key) {
    if (key === null || key === undefined) return null;
    var board = typeof region === "function" ? region("board") : null;
    if (board && board.querySelector) {
      var esc = window.CSS && window.CSS.escape ? window.CSS.escape(String(key)) : String(key).replace(/["\\]/g, "\\$&");
      var found = board.querySelector('section.topic[data-topic="' + esc + '"]');
      if (found) return found;
    }
    return anchorNode("t:" + key);
  }

  function virtualHydrateForTarget(id) {
    if (!id) return false;
    var live = $(id);
    if (live && live.hasAttribute && live.hasAttribute("data-wb-virtual")) {
      return virtualHydrate(live, { immediate: true });
    }
    if (live) return false;
    var foundKey = null;
    virtualStore.forEach(function (rec, k) {
      if (foundKey !== null) return;
      if (rec.stashed && virtualNodeContainsId(rec.stashed, id)) { foundKey = k; return; }
      if (rec.children) {
        for (var i = 0; i < rec.children.length; i++) {
          if (virtualNodeContainsId(rec.children[i], id)) { foundKey = k; return; }
        }
      }
    });
    if (foundKey === null) return false;
    var sec = virtualFindTopic(foundKey);
    return sec ? virtualHydrate(sec, { immediate: true }) : false;
  }

  function virtualHydrateLazyTopics() {
    var keys = [];
    virtualStore.forEach(function (rec, k) {
      if (rec.stashed && virtualNodeHasLazyGap(rec.stashed)) { keys.push(k); return; }
      if (rec.children) {
        for (var i = 0; i < rec.children.length; i++) {
          if (virtualNodeHasLazyGap(rec.children[i])) { keys.push(k); return; }
        }
      }
    });
    var hydrated = false;
    for (var j = 0; j < keys.length; j++) {
      var sec = virtualFindTopic(keys[j]);
      if (sec && virtualHydrate(sec, { immediate: true })) hydrated = true;
    }
    return hydrated;
  }

  function virtualSearchRoots(topicOrKey) {
    var k = typeof topicOrKey === "string" ? topicOrKey : topicKey(topicOrKey);
    if (k === null || k === undefined) return [];
    var rec = virtualStore.get(k);
    if (!rec) return [];
    if (rec.stashed) return [rec.stashed];
    if (rec.children) {
      return rec.children.filter(function (c) { return c && c.nodeType === 1; });
    }
    return [];
  }

  function virtualHydrateLazySearch() {
    if (!virtualStore.size) return Promise.resolve(0);
    if (!window.wbHistory || typeof window.wbHistory.hydrateDetached !== "function") return Promise.resolve(0);
    var names = [];
    virtualStore.forEach(function (rec, k) {
      if (rec.stashed && virtualNodeHasLazyGap(rec.stashed)) { names.push(k); return; }
      if (rec.children) {
        for (var i = 0; i < rec.children.length; i++) {
          if (virtualNodeHasLazyGap(rec.children[i])) { names.push(k); return; }
        }
      }
    });
    if (!names.length) return Promise.resolve(0);
    return window.wbHistory.hydrateDetached(virtualSearchRoots, names);
  }

  function virtualPrune(presentKeys) {
    virtualStats.prunes++;
    anchorCache = null;
    virtualNearSet.forEach(function (n) { if (!n || !n.isConnected) virtualNearSet.delete(n); });
    virtualExemptSet.forEach(function (n) { if (!n || !n.isConnected) virtualExemptSet.delete(n); });
    virtualExemptDirty.forEach(function (n) { if (!n || !n.isConnected || !virtualExemptSet.has(n)) virtualExemptDirty.delete(n); });
    if (!virtualStore.size) return 0;
    var present;
    if (presentKeys instanceof Set) {
      present = presentKeys;
    } else if (Array.isArray(presentKeys)) {
      present = new Set(presentKeys);
    } else {
      present = new Set();
      var board = typeof region === "function" ? region("board") : null;
      if (board && board.querySelectorAll) {
        var allBoardTopics = board.querySelectorAll("section.topic[data-topic]");
        for (var bi = 0; bi < allBoardTopics.length; bi++) {
          var btk = topicKey(allBoardTopics[bi]);
          if (btk !== null) present.add(btk);
        }
      }
      var list = anchorCards(true);
      for (var i = 0; i < list.length; i++) {
        var tk = topicKey(list[i]);
        if (tk !== null) present.add(tk);
      }
    }
    if (doc.querySelectorAll) {
      var stageTopics = doc.querySelectorAll(".overview-preview-stage > section.topic[data-topic]");
      for (var si = 0; si < stageTopics.length; si++) {
        var stk = topicKey(stageTopics[si]);
        if (stk !== null) present.add(stk);
      }
    }
    var pruned = 0;
    Array.from(virtualStore.keys()).forEach(function (k) {
      if (!present.has(k)) {
        virtualStore.delete(k);
        if (typeof wbUpdateInvalidateVirtual === "function") wbUpdateInvalidateVirtual(k);
        pruned++;
      }
    });
    return pruned;
  }

  var virtualPhaseQueued = false;
  function virtualReconcile(opts) {
    // Topic collapse captures scroll owners and frame sizes after rendering.
    if ((typeof swapBoot !== "undefined" && swapBoot && !anchorBootReady) ||
        (((typeof anchorPhased !== "undefined" && anchorPhased) || (typeof swapBoot !== "undefined" && swapBoot)) && !freeActive)) {
      if (!virtualPhaseQueued) {
        virtualPhaseQueued = true;
        sessionRaf(function () { virtualPhaseQueued = false; virtualReconcile({ full: true }); });
      }
      return false;
    }
    var scrubbing = typeof dialScrubbing !== "undefined" && !!dialScrubbing && !(opts && opts.force);
    if (scrubbing) return false;
    var bounded = !!anchorSized.bounded;
    var full = !!(opts && opts.full) || !virtualInitialized || virtualLastBounded !== bounded || virtualLastNearSlots !== virtualNearSlots;
    var list = anchorCards(full);
    var cur = anchorCurrent() || list[0] || null;
    var activeIdx = cur && anchorCache && anchorCache.indexByNode.has(cur) ? anchorCache.indexByNode.get(cur) : (cur ? list.indexOf(cur) : 0);
    if (activeIdx < 0) activeIdx = 0;
    var changed = false;

    if (!bounded) {
      virtualInitialized = true;
      virtualLastBounded = false;
      virtualLastNearSlots = virtualNearSlots;
      virtualNearSet.clear();
      virtualExemptSet.clear();
      virtualExemptDirty.clear();
      var hidden = typeof boardRevealHidden === "function" && boardRevealHidden();
      if (virtualStore.size) {
        Array.from(virtualStore.keys()).forEach(function (k) {
          var sec = virtualFindTopic(k);
          // A column hidden at a session switch has no box to tell unbounded from
          // unmeasured: hydrate the anchor's window now, the rest once it shows.
          if (sec && (!hidden || virtualIsNearNode(sec)) && virtualHydrate(sec, { immediate: sec === cur })) changed = true;
        });
      }
      if (opts && opts.full) virtualPrune();
      return changed;
    }

    var lo, hi;
    if (opts && opts.window && typeof opts.window.start === "number" && typeof opts.window.end === "number") {
      lo = list.length ? Math.max(0, Math.min(list.length - 1, opts.window.start)) : 0;
      hi = list.length ? Math.max(-1, Math.min(list.length - 1, opts.window.end)) : -1;
    } else if (typeof freeActive !== "undefined" && freeActive && freeWinEnd >= freeWinStart && list.length) {
      lo = Math.max(0, Math.min(list.length - 1, freeWinStart));
      hi = Math.min(list.length - 1, freeWinEnd);
    } else {
      lo = list.length ? Math.max(0, activeIdx - virtualNearSlots) : 0;
      hi = list.length ? Math.min(list.length - 1, activeIdx + virtualNearSlots) : -1;
    }
    var nextNear = new Set();
    for (var ni = lo; ni <= hi; ni++) {
      virtualStats.slotVisits++;
      nextNear.add(list[ni]);
    }

    if (full) {
      virtualStats.fullReconciles++;
      virtualInitialized = true;
      virtualLastBounded = true;
      virtualLastNearSlots = virtualNearSlots;
      var items = list.map(virtualDescribeNode);
      var useExplicitWindow = !!(opts && opts.window) || (typeof freeActive !== "undefined" && freeActive && freeWinEnd >= freeWinStart);
      var plan;
      if (useExplicitWindow) {
        plan = {
          skip: false,
          actions: items.map(function (it, idx) {
            if (!it || !it.isTopic) return { index: idx, key: it && it.key || null, action: "exempt" };
            var inWindow = idx >= lo && idx <= hi;
            if (inWindow || virtualIsItemExempt(it)) return { index: idx, key: it.key, action: it.collapsed ? "hydrate" : "keep" };
            return { index: idx, key: it.key, action: it.collapsed ? "keep-collapsed" : "collapse" };
          })
        };
      } else {
        plan = planBoardVirtualWindow(items, activeIdx, {
          nearSlots: virtualNearSlots,
          enabled: true,
          scrubbing: false
        });
      }
      if (plan.skip) return false;
      virtualNearSet = nextNear;
      virtualExemptSet = new Set();
      virtualExemptDirty = new Set();
      // Hydrate newly near or newly exempt topics first, then collapse far ones.
      for (var h = 0; h < plan.actions.length; h++) {
        if (plan.actions[h].action === "hydrate") {
          if (virtualHydrate(list[h], { immediate: h === activeIdx })) changed = true;
        }
        if (!nextNear.has(list[h]) && items[h] && items[h].isTopic && virtualIsItemExempt(items[h])) {
          virtualExemptSet.add(list[h]);
        }
      }
      var preScrollTops = opts && opts.preScrollTops;
      for (var c = 0; c < plan.actions.length; c++) {
        if (plan.actions[c].action === "collapse") {
          var preTop = preScrollTops && preScrollTops.has(list[c]) ? preScrollTops.get(list[c]) : undefined;
          if (virtualCollapse(list[c], items[c], typeof preTop === "number" ? { preScrollTop: preTop } : undefined)) changed = true;
        }
      }
    } else {
      // Steady-state O(1) delta reconcile: inspect ONLY leaving slots and
      // previously-exempt far topics whose exemption state changed (dirty);
      // never revisit unchanged far exempt topics or prune virtualStore during
      // normal navigation.
      virtualStats.deltaReconciles++;
      var candidates = [];
      virtualNearSet.forEach(function (prevNode) {
        virtualStats.slotVisits++;
        if (!prevNode || !prevNode.isConnected || nextNear.has(prevNode)) return;
        if (prevNode.hasAttribute && prevNode.hasAttribute("data-wb-virtual")) return;
        candidates.push(prevNode);
      });
      if (virtualExemptDirty.size) {
        Array.from(virtualExemptDirty).forEach(function (exNode) {
          virtualExemptDirty.delete(exNode);
          virtualStats.slotVisits++;
          if (!exNode || !exNode.isConnected || nextNear.has(exNode)) {
            virtualExemptSet.delete(exNode);
            return;
          }
          if (virtualExemptSet.has(exNode) && candidates.indexOf(exNode) < 0) candidates.push(exNode);
        });
      }
      if (freeDeferredCollapse.size) {
        Array.from(freeDeferredCollapse).forEach(function (dn) {
          freeDeferredCollapse.delete(dn);
          virtualStats.slotVisits++;
          if (!dn || !dn.isConnected || nextNear.has(dn)) return;
          if (dn.hasAttribute && dn.hasAttribute("data-wb-virtual")) return;
          if (candidates.indexOf(dn) < 0) candidates.push(dn);
        });
      }
      virtualNearSet = nextNear;
      var entering = [];
      for (var ei = lo; ei <= hi; ei++) {
        var en = list[ei];
        virtualExemptSet.delete(en);
        virtualExemptDirty.delete(en);
        if (en && en.hasAttribute && en.hasAttribute("data-wb-virtual")) {
          entering.push({ node: en, immediate: ei === activeIdx });
        }
      }
      for (var eh = 0; eh < entering.length; eh++) {
        if (virtualHydrate(entering[eh].node, { immediate: entering[eh].immediate })) changed = true;
      }
      var preScrollTopsDelta = opts && opts.preScrollTops;
      for (var ci = 0; ci < candidates.length; ci++) {
        var cn = candidates[ci];
        virtualExemptDirty.delete(cn);
        var desc = virtualDescribeNode(cn);
        if (!desc.isTopic) {
          virtualExemptSet.delete(cn);
          continue;
        }
        if (virtualIsItemExempt(desc)) {
          virtualExemptSet.add(cn);
          if (desc.collapsed && virtualHydrate(cn, { immediate: false })) changed = true;
        } else {
          virtualExemptSet.delete(cn);
          var preTopDelta = preScrollTopsDelta && preScrollTopsDelta.has(cn) ? preScrollTopsDelta.get(cn) : undefined;
          if (!desc.collapsed && virtualCollapse(cn, desc, typeof preTopDelta === "number" ? { preScrollTop: preTopDelta } : undefined)) changed = true;
        }
      }
    }

    // Ensure any Overview Quick Look previewed node outside #r-board is hydrated.
    var livePreview = doc.querySelector && doc.querySelector(".overview-preview-stage > section.topic[data-wb-virtual]");
    if (livePreview) {
      if (virtualHydrate(livePreview, { immediate: true })) changed = true;
    }
    if (opts && opts.prune) virtualPrune();
    return changed;
  }

  window.WsBoardVirtual = {
    nearSlots: function (n) {
      if (typeof n === "number" && n >= 0) { virtualNearSlots = Math.floor(n); virtualReconcile({ full: true }); }
      return virtualNearSlots;
    },
    plan: planBoardVirtualWindow,
    isExempt: virtualIsItemExempt,
    isNear: virtualIsNearNode,
    hydrate: virtualHydrate,
    hydrateForTarget: virtualHydrateForTarget,
    collapse: virtualCollapse,
    reconcile: virtualReconcile,
    markExemptDirty: virtualMarkExemptDirty,
    prune: virtualPrune,
    searchRoots: virtualSearchRoots,
    detachedNodes: virtualSearchRoots,
    hydrateLazySearch: virtualHydrateLazySearch,
    stats: function () { return Object.assign({}, virtualStats); },
    resetStats: function () {
      virtualStats.describes = 0;
      virtualStats.prunes = 0;
      virtualStats.fullReconciles = 0;
      virtualStats.deltaReconciles = 0;
      virtualStats.slotVisits = 0;
      virtualStats.frameIndexes = 0;
    },
    hasStashed: function (k) { var r = virtualStore.get(k); return !!(r && r.stashed); },
    collapsedCount: function () { return virtualStore.size; }
  };
  // A swap (dashboard-session-swap.js) ends the board this page showed: its
  // card anchor, free-canvas window and stashed bodies go with it, and the
  // swapped-in board starts from its own stored card (ANCHOR_STORE, named
  // by the page's new address).
  if (typeof onSessionReset === "function") onSessionReset(function () {
    if (typeof boardGestureDispose === "function") boardGestureDispose();
    if (typeof freeCancelTimers === "function") freeCancelTimers();
    [freeStageRaf, freePinRaf].forEach(function (id) { if (id && typeof cancelAnimationFrame === "function") cancelAnimationFrame(id); });
    clearTimeout(freePinTimer);
    if (freeCardRO) freeCardRO.disconnect();
    anchorKey = anchorLast = anchorFaceEl = anchorReplyEl = anchorCache = anchorCap0 = anchorCapR0 = anchorCap1 = anchorLastNode = anchorProg = null;
    anchorBotNodes = []; anchorUserScroll = 0; anchorProgSeq++;
    freeActive = freeSuspended = freeStagePending = freeTopRebasePending = freePendingScrollEnd = false;
    freeWinStart = 0; freeWinEnd = -1; freeAnchorIdx = 0; freeStageRaf = freePinRaf = freePinTimer = 0;
    freeCardRO = freeJump = freePin = null; freeLastScrollTop = freeLastShift = freeStageWant = 0;
    freePos = new Map(); freeLaidH = new Map(); freeObserved = new Set(); freeParkedByUs = new WeakSet(); freeDeferredCollapse = new Set();
    virtualStore = new Map(); virtualNearSet = new Set(); virtualExemptSet = new Set(); virtualExemptDirty = new Set();
    virtualInitialized = false; virtualLastBounded = null;
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    ANCHOR_STORE = "ws.dashboard.board-card." + location.pathname + location.search.replace(/&anchor=[^&]*/, "");
    freeHeightCache = typeof boardHeightCache === "function" ? boardHeightCache() : new Map();
  });
