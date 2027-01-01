  // --- right-side board dial --------------------------------------------------
  // Center-locked rotary vernier dial straddling #bcol's right edge for bounded
  // snap-deck layouts (.live, .history, .worktree; never .dgrid.board).
  // Renders a fixed center reticle over a GPU-translated vertical strip of up
  // to 18 slotted items (card-kind icons for active & +/-1..+/-2, graduated
  // vernier ticks for outer items). Freezes the sliding window during pointer
  // scrub so pointer capture never breaks, throttles scrub aligns to at most
  // 1 rAF/frame (zero idle rAF).
  // While hovered, keyboard-focused or scrubbed the dial opens a decorative
  // title legend to its left: one row per visible dot, at the same slot.
  var DIAL_MAX = 18;
  var DIAL_SLOT = 22;
  var DIAL_OPEN_SLOT = 16; // open pitch; a short pane shrinks it further
  var DIAL_CLEAR = 30;     // room for the cues above and below the open strip
  var DIAL_MARGIN = 8;     // the nav's own gap to the pane's edge
  var DIAL_OVERHANG = 72;  // how far the legend box may reach past the nav
  var DIAL_SVG_NS = "http://www.w3.org/2000/svg";
  var dialEl = null, dialMask = null, dialTrack = null, dialTip = null;
  var dialCards = [], dialIndexByNode = new Map(), dialActive = -1, dialWinStart = 0, dialWinEnd = 0;
  var dialDots = [];
  var dialVtierPos = NaN, dialScrollPos = NaN; // dialScrollPos: last reported reading position
  var dialScrubbing = false, dialScrub = null, dialSwallowClick = false;
  var dialWheel = null, dialTipIdx = -1;
  // Legend. dialOpening: wanted, its geometry frame has not run yet.
  var dialFly = null, dialRowBox = null, dialRows = [], dialCueUp = null, dialCueDown = null, dialCueMore = null;
  var dialOpen = false, dialOpening = false, dialQueued = false, dialFrameRan = false;
  var dialHover = false, dialDismissed = false, dialPointY = NaN, dialHoverSlot = -1;
  var dialGeo = null, dialPitch = DIAL_SLOT, dialVars = {}, dialWatchers = [];
  // The card picked with the pointer on the open legend. It stays the active
  // item, and its window stays put, until dialRelease.
  var dialHold = null;

  function boardDialWindow(total, active, maxVis) {
    var cap = maxVis || DIAL_MAX;
    if (total <= 0) return { start: 0, end: 0, moreUp: false, moreDown: false };
    if (total <= cap) return { start: 0, end: total, moreUp: false, moreDown: false };
    var idx = active >= 0 && active < total ? active : 0;
    var start = Math.max(0, Math.min(total - cap, idx - Math.floor(cap / 2)));
    var end = start + cap;
    return { start: start, end: end, moreUp: start > 0, moreDown: end < total };
  }

  function boardDialTier(index, active) {
    if (active < 0) return 3;
    var d = Math.abs(index - active);
    return d === 0 ? 0 : d === 1 ? 1 : d === 2 ? 2 : 3;
  }

  function boardDialVtier(dist) {
    var a = Math.abs(dist);
    return a < 0.5 ? 0 : a < 1.5 ? 1 : a < 2.5 ? 2 : a < 3.5 ? 3 : a < 4.5 ? 4 : 5;
  }

  function dialSetAttr(el, name, val) {
    if (val === null || val === undefined || val === "") {
      if (el.hasAttribute(name)) el.removeAttribute(name);
    } else if (el.getAttribute(name) !== val) {
      el.setAttribute(name, val);
    }
  }

  var DIAL_STATE_MAP = {
    implementing: ["impl", "js.wb.state.implementing"],
    researching: ["research", "js.wb.state.researching"],
    discussing: ["discuss", "js.wb.state.discussing"],
    waiting: ["wait", "js.wb.state.waiting"],
    "awaiting-confirmation": ["confirm", "js.wb.state.awaiting-confirmation"],
    closed: ["closed", "js.board.filter.closed"]
  };

  var DIAL_ICON_SHAPES = {
    topic: [
      ["path", { d: "M3.2 4.2h9.6a1.4 1.4 0 0 1 1.4 1.4v4.6a1.4 1.4 0 0 1-1.4 1.4H7.2l-2.6 2v-2H3.2a1.4 1.4 0 0 1-1.4-1.4V5.6a1.4 1.4 0 0 1 1.4-1.4Z" }]
    ],
    closed: [
      ["circle", { cx: "8", cy: "8", r: "5.6" }],
      ["path", { d: "M5.6 8.2l1.7 1.7 3.2-3.4" }]
    ],
    terminal: [
      ["rect", { x: "2.2", y: "3", width: "11.6", height: "10", rx: "1.8" }],
      ["path", { d: "M5 6.4L7.2 8.2 5 10" }],
      ["path", { d: "M8.6 10h2.6" }]
    ],
    file: [
      ["path", { d: "M4.2 2.4h5.2l3 3v8.2a1 1 0 0 1-1 1H4.2a1 1 0 0 1-1-1V3.4a1 1 0 0 1 1-1Z" }],
      ["path", { d: "M9.4 2.4v3h3" }]
    ],
    diff: [
      ["rect", { x: "2.4", y: "2.6", width: "11.2", height: "10.8", rx: "1.8" }],
      ["path", { d: "M6 6.2h4" }],
      ["path", { d: "M8 4.4v3.6" }],
      ["path", { d: "M6 10.6h4" }]
    ],
    web: [
      ["circle", { cx: "8", cy: "8", r: "5.6" }],
      ["path", { d: "M2.6 8h10.8" }],
      ["path", { d: "M8 2.4c1.6 1.6 1.6 9.6 0 11.2M8 2.4c-1.6 1.6-1.6 9.6 0 11.2" }]
    ],
    explorer: [
      ["path", { d: "M2.4 5a1.2 1.2 0 0 1 1.2-1.2h3l1.3 1.4h4.5a1.2 1.2 0 0 1 1.2 1.2v5.4a1.2 1.2 0 0 1-1.2 1.2H3.6a1.2 1.2 0 0 1-1.2-1.2V5Z" }]
    ],
    note: [
      ["rect", { x: "2.6", y: "2.6", width: "10.8", height: "10.8", rx: "1.8" }],
      ["path", { d: "M5.2 6h5.6M5.2 8.6h5.6M5.2 11.2h3.4" }]
    ]
  };

  function dialClamp(v, lo, hi) { return Math.max(lo, Math.min(hi, v)); }
  function dialPx(v) { return Math.round(v * 100) / 100 + "px"; }
  function dialSetStyle(el, name, val) {
    var set = el._dialCss || (el._dialCss = {});
    if (set[name] === val) return;
    set[name] = val;
    el.style[name] = val;
  }
  function dialSetVar(name, val) {
    if (dialVars[name] === val) return;
    dialVars[name] = val;
    dialEl.style.setProperty(name, val);
  }
  function dialSetText(el, val) { if (el.textContent !== val) el.textContent = val; }

  function dialMakeSvg(kind) {
    var shapes = DIAL_ICON_SHAPES[kind] || DIAL_ICON_SHAPES.note;
    var svg = doc.createElementNS(DIAL_SVG_NS, "svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("aria-hidden", "true");
    for (var i = 0; i < shapes.length; i++) {
      var node = doc.createElementNS(DIAL_SVG_NS, shapes[i][0]);
      var attrs = shapes[i][1];
      var keys = Object.keys(attrs);
      for (var j = 0; j < keys.length; j++) node.setAttribute(keys[j], attrs[keys[j]]);
      svg.appendChild(node);
    }
    return svg;
  }

  function dialCardTitle(el) {
    if (!el) return "";
    if (el.hasAttribute("data-topic")) {
      var tn = el.querySelector && el.querySelector(":scope > .tophead > .tbar .tname");
      return (tn && tn.textContent ? tn.textContent.trim() : "") || el.getAttribute("data-topic") || "";
    }
    var t = el.querySelector && el.querySelector(".bc-hd .bc-nm, .bc-hd [data-rail-name]");
    return (t && t.textContent ? t.textContent.trim() : "") || el.getAttribute("data-kind") || el.getAttribute("data-card") || "";
  }

  function dialCardIconKind(el) {
    if (!el) return "note";
    if (el.hasAttribute("data-topic")) {
      return el.classList.contains("closed") ? "closed" : "topic";
    }
    var k = (el.getAttribute("data-kind") || "").toLowerCase();
    var kb = el.querySelector && el.querySelector(".bc-hd .bc-kind");
    var badge = (kb && kb.textContent ? kb.textContent.trim() : "").toLowerCase();
    if (k === "terminal" || k.indexOf("term") >= 0 || badge === "term" || badge === "terminal") return "terminal";
    if (k === "web" || badge === "web") return "web";
    if (k === "explorer" || k === "files" || badge === "files" || badge === "explorer") return "explorer";
    if (k === "diff" || badge === "diff") return "diff";
    if (k === "preview" || k === "file") {
      if (el.querySelector && el.querySelector(".pv-diff")) return "diff";
      var title = dialCardTitle(el).toLowerCase();
      if (title.slice(-5) === ".diff" || title.slice(-6) === ".patch") return "diff";
      return "file";
    }
    if (k === "note") return "note";
    if (badge === "file" || badge === "md" || badge === "code" || badge === "img" || badge === "pdf" || badge === "preview") return "file";
    return "note";
  }

  function dialCardBadge(el) {
    if (!el) return null;
    if (el.hasAttribute("data-topic")) {
      var st = el.classList.contains("closed") ? "closed" : (el.getAttribute("data-state") || "");
      var sm = DIAL_STATE_MAP[st];
      if (!sm) return null;
      var tr = wsT(sm[1]);
      var label = tr && tr !== sm[1] ? tr : (st === "closed" ? "Closed" : st);
      return { text: label, state: sm[0] };
    }
    var kb = el.querySelector && el.querySelector(".bc-hd .bc-kind");
    var kind = (kb && kb.textContent ? kb.textContent.trim() : "") || el.getAttribute("data-kind") || "";
    return kind ? { text: kind, state: "card" } : null;
  }

  function dialCardHasAsks(el) {
    if (!el || !el.hasAttribute("data-topic")) return false;
    var attr = el.getAttribute("data-open-asks");
    if (attr !== null) return attr === "true";
    return !!(el.querySelector && el.querySelector(":scope > .tophead > .tbar > .chip.policy"));
  }

  function dialFormatIndex(idx) {
    var n = idx + 1;
    return "#" + (n < 10 ? "0" + n : String(n));
  }

  function dialEnsureMounted() {
    var col = $("bcol");
    if (!col || !col.parentNode || !anchorSized.bounded) return null;
    if (col.parentNode.classList && col.parentNode.classList.contains("board")) return null;
    if (!dialEl) {
      dialEl = doc.createElement("nav");
      dialEl.id = "bdial";
      dialEl.className = "d-board-dial";
      dialEl.setAttribute("aria-label", wsT("js.board.dial.label"));
      dialEl.hidden = true;
      var reticle = doc.createElement("div");
      reticle.className = "d-board-dial-reticle";
      reticle.setAttribute("aria-hidden", "true");
      dialEl.appendChild(reticle);
      dialMask = doc.createElement("div");
      dialMask.className = "d-board-dial-mask";
      dialTrack = doc.createElement("div");
      dialTrack.className = "d-board-dial-track";
      dialMask.appendChild(dialTrack);
      dialEl.appendChild(dialMask);
      dialBuildFly();
      dialBindEvents(dialEl);
    }
    if (dialEl.parentNode !== col.parentNode) {
      dialReset();
      col.parentNode.insertBefore(dialEl, col.nextSibling);
    }
    return dialEl;
  }

  // Decorative: the dots already carry the titles as their labels.
  function dialBuildFly() {
    function part(cls, box) {
      var n = doc.createElement("div");
      n.className = cls;
      box.appendChild(n);
      return n;
    }
    dialFly = part("d-board-dial-fly", dialEl);
    dialFly.setAttribute("aria-hidden", "true");
    part("d-board-dial-fly-mist", dialFly);
    dialRowBox = part("d-board-dial-fly-rows", dialFly);
    dialCueUp = part("d-board-dial-fly-cue up", dialFly);
    dialCueDown = part("d-board-dial-fly-cue down", dialFly);
    dialCueMore = part("d-board-dial-fly-cue more", dialFly);
  }

  function dialEnsureTip() {
    if (!dialTip) {
      dialTip = doc.createElement("div");
      dialTip.className = "d-board-dial-tip";
      dialTip.setAttribute("role", "tooltip");
      dialTip.hidden = true;
      doc.body.appendChild(dialTip);
    }
    return dialTip;
  }

  function dialHideTip() {
    dialTipIdx = -1;
    if (dialTip && !dialTip.hidden) dialTip.hidden = true;
  }

  function dialShowTip(dotEl, idx) {
    if (dialOpen || dialOpening) return;
    var card = dialCards[idx];
    if (!dotEl || !card || !dialEl || dialEl.hidden) { dialHideTip(); return; }
    var dr = dialEl.getBoundingClientRect();
    var r = dotEl.getBoundingClientRect();
    var vw = window.innerWidth || 1200, vh = window.innerHeight || 800;
    var tip = dialEnsureTip();
    if (dialTipIdx !== idx || tip.hidden) {
      dialTipIdx = idx;
      tip.textContent = "";
      var idxEl = doc.createElement("span");
      idxEl.className = "d-board-dial-tip-idx";
      idxEl.textContent = dialFormatIndex(idx);
      tip.appendChild(idxEl);
      var title = doc.createElement("span");
      title.className = "d-board-dial-tip-title";
      title.textContent = dialCardTitle(card);
      tip.appendChild(title);
      var badge = dialCardBadge(card);
      if (badge && badge.text) {
        var sb = doc.createElement("span");
        sb.className = "d-board-dial-tip-badge d-board-dial-tip-state";
        if (badge.state) sb.setAttribute("data-state", badge.state);
        sb.textContent = badge.text;
        tip.appendChild(sb);
      }
      var asks = dialCardHasAsks(card);
      if (asks) {
        var ab = doc.createElement("span");
        ab.className = "d-board-dial-tip-badge d-board-dial-tip-ask";
        ab.textContent = wsT("js.board.dial.asks");
        tip.appendChild(ab);
      }
      tip.hidden = false;
    }
    var tr = tip.getBoundingClientRect();
    var anchorLeft = dr.width > 0 ? Math.min(r.left, dr.right - 28) : r.left;
    var x = Math.max(8, Math.min(vw - tr.width - 8, anchorLeft - tr.width - 8));
    var cy = r.top + r.height / 2;
    var y = Math.max(8, Math.min(vh - tr.height - 8, cy - tr.height / 2));
    tip.style.transform = "translate3d(" + Math.round(x) + "px, " + Math.round(y) + "px, 0)";
  }

  function dialApplyTrack(pos) {
    if (!dialTrack) return;
    var q;
    if (dialOpen) q = (dialWinStart + (dialWinEnd - dialWinStart - 1) / 2) * dialPitch - dialGeo.shift;
    else q = Math.round(dialClamp(pos, 0, Math.max(0, dialCards.length - 1)) * 100) / 100 * DIAL_SLOT;
    dialSetStyle(dialTrack, "transform", "translate3d(0, " + (-q).toFixed(2) + "px, 0)");
  }

  function dialUpdateVtiers(centerPos, prevPos) {
    var c = Math.round(centerPos * 2) / 2;
    if (c === dialVtierPos) return;
    var prev = isNaN(prevPos) ? c : prevPos;
    dialVtierPos = c;
    var lo = Math.max(dialWinStart, Math.floor(Math.min(prev, c)) - 6);
    var hi = Math.min(dialWinEnd - 1, Math.ceil(Math.max(prev, c)) + 6);
    for (var k = lo; k <= hi; k++) {
      var btn = dialDots[k - dialWinStart];
      if (!btn) continue;
      dialSetAttr(btn, "data-vtier", String(boardDialVtier(k - centerPos)));
    }
  }

  function dialPaintDot(btn, card, idx, active, pos, isFirstEdge, isLastEdge, row) {
    var tier = boardDialTier(idx, active);
    var vtier = boardDialVtier(idx - pos);
    var title = dialCardTitle(card);
    var asks = dialCardHasAsks(card);
    var closed = card.classList.contains("closed");
    var isCard = card.hasAttribute("data-card");
    var iconKind = dialCardIconKind(card);
    var st = closed ? "closed" : (card.getAttribute("data-state") || "");
    dialSetStyle(btn, "top", dialPx(idx * dialPitch));
    if (btn._dialIcon !== iconKind) {
      btn._dialIcon = iconKind;
      var ic = btn._dialIc;
      if (btn._dialSvg && btn._dialSvg.parentNode === ic) ic.removeChild(btn._dialSvg);
      btn._dialSvg = dialMakeSvg(iconKind);
      ic.insertBefore(btn._dialSvg, btn._dialRing);
    }
    dialSetAttr(btn, "data-idx", String(idx));
    dialSetAttr(btn, "data-tier", String(tier));
    dialSetAttr(btn, "data-vtier", String(vtier));
    dialSetAttr(btn, "data-edge", (isFirstEdge || isLastEdge) ? "1" : null);
    dialSetAttr(btn, "data-ask", asks ? "1" : null);
    dialSetAttr(btn, "data-closed", closed ? "1" : null);
    dialSetAttr(btn, "data-kind", isCard ? "card" : "topic");
    dialSetAttr(btn, "data-icon", iconKind);
    dialSetAttr(btn, "data-state", st || null);
    dialSetAttr(btn, "aria-label", title || String(idx + 1));
    dialSetAttr(btn, "aria-current", idx === active ? "true" : null);
    if (!row) return;
    dialSetAttr(row, "data-idx", String(idx));
    dialSetAttr(row, "data-closed", closed ? "1" : null);
    dialSetAttr(row, "aria-current", idx === active ? "true" : null);
    dialSetText(row.firstChild, title || String(idx + 1));
  }

  // --- open geometry --------------------------------------------------------
  // Offsets from the open strip's centre. Dots, rows, reticle and pointer
  // mapping all use the same slots. Without room for 1px slots and the cues,
  // the cues go: every slot has to stay inside the pane.
  function dialTight(half, count) { return 2 * (half - DIAL_CLEAR) < count; }
  function dialPitchFor(half, count) {
    var pitch = 2 * (dialTight(half, count) ? half : half - DIAL_CLEAR) / Math.max(1, count);
    return Math.floor(dialClamp(pitch, 0.1, DIAL_OPEN_SLOT) * 100) / 100;
  }
  function dialSlotY(k, count, pitch) { return (k - (count - 1) / 2) * pitch; }
  function dialSlotAt(y, geo, count, pitch) {
    return Math.floor((y - (geo.center - count * pitch / 2)) / pitch);
  }
  function dialVisible() { return Math.min(DIAL_MAX, dialCards.length); }
  function dialWinClamp(start) { return dialClamp(start, 0, Math.max(0, dialCards.length - DIAL_MAX)); }

  // Frozen during a scrub, shifted only as far as needed while held, and
  // centred on the active item otherwise.
  function dialWindowFor(active) {
    var total = dialCards.length, start;
    if (dialScrubbing && dialScrub) start = dialScrub.frozenStart;
    else if (dialHold) start = dialClamp(dialWinStart, active - DIAL_MAX + 1, active);
    else return boardDialWindow(total, active, DIAL_MAX);
    start = dialWinClamp(start);
    var end = Math.min(total, start + DIAL_MAX);
    return { start: start, end: end, moreUp: start > 0, moreDown: end < total };
  }

  function dialPaintRows(count) {
    while (dialRows.length < count) {
      var row = doc.createElement("div");
      row.className = "d-board-dial-fly-row";
      var title = doc.createElement("span");
      title.className = "d-board-dial-fly-row-title";
      row.appendChild(title);
      dialRowBox.appendChild(row);
      dialRows.push(row);
    }
    while (dialRows.length > count) dialRowBox.removeChild(dialRows.pop());
    dialSetAttr(dialEl, "data-tight", dialTight(dialGeo.half, count) ? "1" : null);
    dialSetVar("--dial-pitch", dialPx(dialPitch));
    dialSetVar("--dial-band", dialPx(count * dialPitch));
    dialSetVar("--dial-font", dialPx(Math.min(10.5, dialPitch / 1.1)));
    dialSetVar("--dial-icon", String(Math.round(dialPitch / DIAL_OPEN_SLOT * 1000) / 1000));
    for (var k = 0; k < count; k++) {
      dialSetStyle(dialRows[k], "top", "calc(50% + " + dialPx(dialSlotY(k, count, dialPitch) - dialPitch / 2) + ")");
    }
  }

  // The active item can lie outside a frozen window; nothing is marked then.
  function dialPaintReticle() {
    var out = dialActive < dialWinStart || dialActive >= dialWinEnd;
    dialSetAttr(dialEl, "data-active-out", out ? "1" : null);
    if (!out) dialSetVar("--dial-active", dialPx(dialSlotY(dialActive - dialWinStart, dialWinEnd - dialWinStart, dialPitch)));
  }

  // From cached state only: the pointer's slot, else the focused dot's.
  function dialPaintHover() {
    var count = dialWinEnd - dialWinStart, slot = -1;
    if (dialOpen && !isNaN(dialPointY)) slot = dialSlotAt(dialPointY, dialGeo, count, dialPitch);
    else if (dialOpen) {
      var dot = dialFocusedDot();
      if (dot) slot = parseInt(dot.getAttribute("data-idx"), 10) - dialWinStart;
    }
    if (!(slot >= 0 && slot < count)) slot = -1;
    if (slot === dialHoverSlot) return;
    [[dialHoverSlot, null], [slot, "1"]].forEach(function (mark) {
      if (dialRows[mark[0]]) dialSetAttr(dialRows[mark[0]], "data-hover", mark[1]);
      if (dialDots[mark[0]]) dialSetAttr(dialDots[mark[0]], "data-hover", mark[1]);
    });
    dialHoverSlot = slot;
  }

  // Closed topics the board has not loaded yet. Read-only: never a control.
  function dialUnloaded() {
    var board = region("board");
    var more = board && board.querySelector("button.closed-more[data-closed-more]");
    if (!more || more.hidden || more.hasAttribute("data-state-filtered")) return 0;
    var n = parseInt(more.getAttribute("data-closed-more"), 10);
    return n > 0 ? n : 0;
  }

  function dialPaintMore(n) {
    var key = "js.board.filter.closed", label = n ? wsT(key) : "";
    dialSetText(dialCueMore, n ? "+" + n + (label && label !== key ? " " + label : "") : "");
  }

  function dialPaintWindow(win, active, pos) {
    var start = win.start, end = win.end, count = Math.max(0, end - start);
    dialPitch = dialOpen ? dialPitchFor(dialGeo.half, count) : DIAL_SLOT;
    if (dialOpen) dialPaintRows(count);
    while (dialDots.length < count) {
      var b = doc.createElement("button");
      b.type = "button";
      b.className = "d-board-dial-dot";
      var ic = doc.createElement("span");
      ic.className = "d-board-dial-ic";
      ic.setAttribute("aria-hidden", "true");
      var ring = doc.createElement("span");
      ring.className = "d-board-dial-ring";
      ic.appendChild(ring);
      var tick = doc.createElement("span");
      tick.className = "d-board-dial-tick";
      tick.setAttribute("aria-hidden", "true");
      b.appendChild(ic);
      b.appendChild(tick);
      b._dialIc = ic;
      b._dialRing = ring;
      b._dialSvg = null;
      b._dialIcon = "";
      dialTrack.appendChild(b);
      dialDots.push(b);
    }
    while (dialDots.length > count) {
      var rem = dialDots.pop();
      if (rem.parentNode) rem.parentNode.removeChild(rem);
    }
    for (var i = 0; i < count; i++) {
      var idx = start + i;
      dialPaintDot(dialDots[i], dialCards[idx], idx, active, pos, win.moreUp && i === 0, win.moreDown && i === count - 1, dialOpen ? dialRows[i] : null);
    }
    dialWinStart = start;
    dialWinEnd = end;
    dialVtierPos = Math.round(pos * 2) / 2;
    dialApplyTrack(pos);
    if (!dialOpen) return;
    var below = dialCards.length - end;
    dialSetText(dialCueUp, start > 0 ? "\u25b2 " + start : "");
    dialSetText(dialCueDown, below > 0 ? "\u25bc " + below : "");
    dialPaintReticle();
    dialPaintHover();
  }

  // Repaint around the active item without a layout read. At rest the strip
  // sits at the fractional reading position; open, it only moves by window.
  function dialRepaint() {
    var rest = !dialOpen && !dialScrubbing && isFinite(dialScrollPos);
    dialPaintWindow(dialWindowFor(dialActive), dialActive, rest ? dialClamp(dialScrollPos, 0, dialCards.length - 1) : dialActive);
  }

  // The held item's index. Its own settling scroll leaves the selection
  // alone, so a different selection is a new pick or jump, which takes over.
  function dialHeldIndex() {
    if (!dialHold) return -1;
    var cur = anchorCurrent();
    if (cur && dialIndexByNode.has(cur)) dialHold = cur;
    if (!dialIndexByNode.has(dialHold)) { dialHold = null; return -1; }
    return dialIndexByNode.get(dialHold);
  }

  // Without a hold the active item is the one last reported as being read.
  function dialFollow() {
    if (!dialEl || dialEl.hidden || !dialCards.length) return;
    var idx = dialHeldIndex();
    if (idx < 0) idx = isFinite(dialScrollPos) ? Math.round(dialScrollPos) : dialActive;
    dialActive = dialClamp(idx, 0, dialCards.length - 1);
    dialRepaint();
  }

  function dialRelease() {
    if (!dialHold) return;
    dialHold = null;
    if (!dialScrubbing) dialFollow();
  }

  // --- legend open state ----------------------------------------------------
  function dialFocusedDot() { return dialEl.querySelector(".d-board-dial-dot:focus-visible"); }

  function dialConcealed() {
    var r = doc.documentElement;
    return r.hasAttribute("data-overview") || r.hasAttribute("data-gal-away") || r.hasAttribute("data-file-preview") ||
      r.hasAttribute("data-board-max") || r.getAttribute("data-compact") === "1";
  }

  function dialWanted() {
    return !!(dialEl && dialEl.parentNode && !dialEl.hidden && !dialDismissed && !dialConcealed() &&
      (dialHover || dialScrubbing || dialFocusedDot()));
  }

  function dialSyncOpen() {
    if (!dialWanted()) { dialClose(); return; }
    dialHideTip();
    if (dialOpen) return;
    dialOpening = true;
    dialRequestFrame();
  }

  function dialClose(still) {
    dialCancelFrame();
    dialOpening = false;
    var held = dialHold;
    dialHold = null;
    if (!dialOpen) {
      if (held && !still && !dialScrubbing) dialFollow();
      return;
    }
    dialOpen = false;
    dialUnwatch();
    dialEl.removeAttribute("data-open");
    dialSetAttr(dialEl, "data-active-out", null);
    dialPaintHover();
    if (still) return;
    if (dialScrubbing) dialRepaint(); else dialFollow();
  }

  // The dial left the page or changed parent: nothing carries over, and the
  // caller repaints.
  function dialReset() {
    dialHover = dialDismissed = false;
    dialPointY = NaN;
    if (dialScrub) {
      if (dialScrub.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(dialScrub.raf);
      dialScrub = null;
      dialScrubbing = false;
      dialEl.removeAttribute("data-scrub");
    }
    dialClose(true);
  }

  // Live only while the legend is open.
  function dialWatch() {
    var col = $("bcol"), board = region("board"), size = null;
    if (typeof MutationObserver === "function") {
      var root = new MutationObserver(function () {
        if (!dialConcealed()) return;
        dialHover = false;
        dialEndScrub(false);
        dialSyncOpen();
      });
      root.observe(doc.documentElement, { attributes: true, attributeFilter: ["data-overview", "data-gal-away", "data-file-preview", "data-board-max", "data-compact"] });
      dialWatchers.push(root);
      if (board) {
        var more = new MutationObserver(dialRequestFrame);
        more.observe(board, { subtree: true, attributes: true, attributeFilter: ["data-closed-more", "data-state-filtered", "hidden"] });
        dialWatchers.push(more);
      }
    }
    if (col && typeof ResizeObserver === "function") {
      var pane = new ResizeObserver(function (entries) {
        var box = entries[entries.length - 1].contentRect, was = size;
        size = { w: box.width, h: box.height };
        if (was && (was.w !== size.w || was.h !== size.h)) dialRequestFrame();
      });
      pane.observe(col);
      dialWatchers.push(pane);
    }
  }

  function dialUnwatch() {
    dialWatchers.forEach(function (w) { w.disconnect(); });
    dialWatchers = [];
  }

  // --- the dial's frame: read, resolve, write -------------------------------
  var DIAL_JOB = { owner: "board-dial", key: "frame" };

  function dialRequestFrame() {
    // A queued scrub frame measures anyway.
    if (dialQueued || (dialScrub && dialScrub.raf)) return;
    dialQueued = true;
    wsReadPhase(dialMeasure, DIAL_JOB);
  }

  function dialCancelFrame() {
    if (!dialQueued) return;
    dialQueued = false;
    window.wsLayoutScheduler.cancelOwner(DIAL_JOB.owner);
  }

  function dialMeasure() {
    var col = $("bcol"), sc = dialScrubbing ? dialScrub : null;
    dialFrameRan = true;
    if (!col || !dialEl || dialEl.hidden || !dialCards.length) { dialQueued = dialOpening = false; return; }
    var nav = dialEl.getBoundingClientRect(), pane = col.getBoundingClientRect();
    // Free space around the nav's centre, below the floating board toolbar. A
    // short pane moves the open strip down, towards the middle of that space,
    // as far as the nav still holds every slot.
    var reach = nav.height / 2, mid = nav.top + reach;
    var up = mid - pane.top - anchorRailInset(), down = pane.top + pane.height - DIAL_MARGIN - mid;
    var shift = dialClamp(DIAL_MAX * DIAL_OPEN_SLOT / 2 + DIAL_CLEAR - up, 0, Math.max(0, (Math.min(down, reach + DIAL_CLEAR) - up) / 2));
    var space = Math.min(up + shift, down - shift), half = Math.min(space, reach + DIAL_CLEAR - shift);
    var geo = { center: mid + shift, shift: shift, half: half, left: nav.left, right: nav.left + nav.width, top: nav.top, bottom: nav.top + nav.height,
      over: Math.min(space - reach, DIAL_OVERHANG) };
    if (sc && !isNaN(sc.y)) {
      var count = dialVisible();
      sc.target = dialWinClamp(sc.frozenStart) + dialClamp(dialSlotAt(sc.y, geo, count, dialPitchFor(half, count)), 0, count - 1);
    }
    var unloaded = dialUnloaded();
    wsWritePhase(function () { dialPaintFrame(geo, sc, unloaded); }, DIAL_JOB);
  }

  function dialPaintFrame(geo, sc, unloaded) {
    dialQueued = dialOpening = false;
    dialGeo = geo;
    if (sc) {
      dialPointY = sc.y;
      if (sc.target >= 0) dialActive = dialClamp(sc.target, 0, dialCards.length - 1);
    }
    var opens = !dialOpen && dialWanted();
    if (opens) dialOpen = true;
    if (!dialOpen) { if (sc) dialRepaint(); return; }
    dialSetVar("--dial-over", dialPx(geo.over));
    dialSetVar("--dial-shift", dialPx(geo.shift));
    dialPaintMore(unloaded);
    dialRepaint();
    if (!opens) return;
    dialEl.setAttribute("data-open", "1");
    dialWatch();
  }

  // Run the frame now, outside any listener-side layout read. An exhausted
  // read budget gets one more pass.
  function dialRunFrame() {
    var scheduler = window.wsLayoutScheduler, release = scheduler.holdFrames();
    dialFrameRan = false;
    try {
      dialQueued = true;
      wsReadPhase(dialMeasure, DIAL_JOB);
      scheduler.flush();
      if (!dialFrameRan) scheduler.flush();
    } finally {
      dialCancelFrame();
      release();
    }
  }

  function boardDialSync() {
    var rootEl = doc.documentElement;
    var list = anchorCards();
    dialCards = list;
    dialIndexByNode = new Map();
    for (var di = 0; di < list.length; di++) dialIndexByNode.set(list[di], di);
    var show = !!(anchorSized.bounded && list.length > 1);
    if (show) {
      if (!dialEnsureMounted()) show = false;
    }
    if (show) {
      if (!rootEl.hasAttribute("data-board-dial")) rootEl.setAttribute("data-board-dial", "");
    } else {
      if (rootEl.hasAttribute("data-board-dial")) rootEl.removeAttribute("data-board-dial");
    }
    if (!dialEl) return;
    if (!show) {
      dialReset();
      if (!dialEl.hidden) dialEl.hidden = true;
      dialHideTip();
      dialActive = -1;
      dialVtierPos = dialScrollPos = NaN;
      return;
    }
    if (dialEl.hidden) dialEl.hidden = false;
    var cur = anchorCurrent(), idx = cur ? list.indexOf(cur) : 0, frac = NaN;
    var col = $("bcol");
    if (col && BoardViewport.free()) {
      frac = BoardViewport.model().fractionalIndex(col.scrollTop, anchorSized.inset);
      if (!dialScrubbing) idx = dialClamp(Math.round(frac), 0, list.length - 1);
    }
    dialScrollPos = frac;
    var held = dialHeldIndex();
    dialActive = held >= 0 ? held : Math.max(0, idx);
    dialRepaint();
    if (dialOpen) dialPaintMore(dialUnloaded());
  }

  // Smooth fractional scroll sync called from free-canvas scroll ticks.
  // Performs pure GPU translate3d + local vtier updates with zero layout reads.
  function boardDialScroll(pos) {
    if (!dialEl || dialEl.hidden || !dialCards.length) return;
    if (typeof pos !== "number" || !isFinite(pos)) return;
    var clamped = dialScrollPos = dialClamp(pos, 0, dialCards.length - 1);
    if (dialScrubbing) return;
    var idx = dialHeldIndex();
    if (idx < 0) idx = Math.round(clamped);
    if (idx !== dialActive) boardDialMark(dialCards[idx]);
    if (dialOpen) return; // the open strip moves by whole items only
    dialApplyTrack(clamped);
    dialUpdateVtiers(clamped, dialVtierPos);
  }

  // O(1) active-index update called from anchorMark: updates tiers, vtiers,
  // track transform, and slides the window in place when needed without
  // rebuilding DOM or querying topics.
  function boardDialMark(n) {
    if (!dialEl || dialEl.hidden || !dialCards.length) return;
    var idx = n && dialIndexByNode.has(n) ? dialIndexByNode.get(n) : -1;
    if (idx < 0) {
      boardDialSync();
      return;
    }
    if (dialHold) dialHold = n;
    if (idx === dialActive) {
      if (dialOpen) return;
      dialApplyTrack(idx);
      dialUpdateVtiers(idx, dialVtierPos);
      return;
    }
    var prev = dialActive;
    dialActive = idx;
    var win = dialWindowFor(idx);
    if (win.start !== dialWinStart || win.end !== dialWinEnd) {
      dialPaintWindow(win, idx, idx);
      return;
    }
    var lo = Math.max(dialWinStart, Math.min(prev >= 0 ? prev : idx, idx) - 6);
    var hi = Math.min(dialWinEnd - 1, Math.max(prev >= 0 ? prev : idx, idx) + 6);
    for (var k = lo; k <= hi; k++) {
      var btn = dialDots[k - dialWinStart];
      if (!btn) continue;
      dialSetAttr(btn, "data-tier", String(boardDialTier(k, idx)));
      dialSetAttr(btn, "data-vtier", String(boardDialVtier(k - idx)));
      dialSetAttr(btn, "aria-current", k === idx ? "true" : null);
      if (dialOpen) dialSetAttr(dialRows[k - dialWinStart], "aria-current", k === idx ? "true" : null);
    }
    dialVtierPos = idx;
    dialApplyTrack(idx);
    if (dialOpen) dialPaintReticle();
  }

  function dialFlushScrubFrame() {
    var sc = dialScrub;
    if (!sc) return;
    sc.raf = 0;
    dialRunFrame();
    // Outside the frame: a pick inside it would defer its scroll to the next.
    if (sc !== dialScrub || sc.target < 0 || sc.target === sc.lastIdx || !dialCards[sc.target]) return;
    sc.lastIdx = sc.target;
    sc.picked = dialCards[sc.target];
    anchorPick(sc.picked, true);
  }

  function dialEndScrub(commit) {
    var sc = dialScrub;
    if (!sc) return;
    if (sc.raf && typeof cancelAnimationFrame === "function") cancelAnimationFrame(sc.raf);
    sc.raf = 0;
    if (sc.moved) {
      try { dialEl.releasePointerCapture(sc.id); } catch (x) {}
      if (commit) {
        dialRunFrame();
        sc.picked = dialCards[sc.target >= 0 ? sc.target : sc.lastIdx] || null;
        if (dialGeo && (sc.x < dialGeo.left || sc.x > dialGeo.right || sc.y < dialGeo.top || sc.y > dialGeo.bottom)) {
          dialHover = false;
          dialPointY = NaN;
        }
      }
    }
    dialScrub = null;
    dialScrubbing = false;
    if (sc.moved) {
      dialEl.removeAttribute("data-scrub");
      dialSwallowClick = true;
      setTimeout(function () { dialSwallowClick = false; }, 0);
      dialHold = dialHover && dialOpen ? sc.picked : null;
      if (commit && sc.picked) anchorPick(sc.picked, true);
      if (typeof virtualReconcile === "function") virtualReconcile();
      dialFollow();
    }
    dialHideTip();
    dialSyncOpen();
  }

  function dialBindEvents(el) {
    function pick(index, key) {
      // A click belongs to the topic shown on that dot. Resolve its identity
      // again after admission, since the index may now name another topic.
      var topic = dialCards[index].getAttribute("data-topic");
      var gate = window.wbPill && window.wbPill.beforeNavigate;
      function land() {
        var batch = topic !== null && gate && boardOrderBatch();
        try {
          var list = dialCards;
          if (topic !== null && gate) {
            if (!gate(land, { reconcileOrder: true })) return;
            list = anchorCards();
            if (key === "Home") index = 0;
            else if (key === "End") index = list.length - 1;
            else index = list.findIndex(function (n) { return n.getAttribute("data-topic") === topic; });
          }
          if (!list[index]) return;
          dialHold = !key && dialHover && (dialOpen || dialOpening) ? list[index] : null;
          anchorPick(list[index]);
        } finally { if (batch) BoardViewport.commitUpdate(batch); }
        if (dialHold) dialFollow();
        var dot = key && dialDots[index - dialWinStart];
        if (dot) { dot.focus({ preventScroll: true }); dialShowTip(dot, index); }
        dialSyncOpen();
        dialPaintHover();
      }
      land();
    }
    el.addEventListener("click", function (e) {
      if (dialSwallowClick) { dialSwallowClick = false; return; }
      var btn = e.target && e.target.closest && e.target.closest(".d-board-dial-dot");
      if (!btn) return;
      var idx = parseInt(btn.getAttribute("data-idx"), 10);
      if (isNaN(idx) || !dialCards[idx]) return;
      pick(idx);
    });

    el.addEventListener("pointerover", function (e) {
      if (dialScrubbing) return;
      var btn = e.target && e.target.closest && e.target.closest(".d-board-dial-dot");
      if (!btn) return;
      var idx = parseInt(btn.getAttribute("data-idx"), 10);
      if (!isNaN(idx)) dialShowTip(btn, idx);
    });

    el.addEventListener("pointerenter", function (e) {
      dialHover = true;
      dialDismissed = false;
      track(e);
      dialSyncOpen();
    });

    function track(e) {
      if (typeof e.clientY === "number") dialPointY = e.clientY;
      if (dialOpen && !dialScrubbing) dialPaintHover();
    }
    el.addEventListener("pointermove", track);

    el.addEventListener("pointerleave", function () {
      dialHover = false;
      if (dialScrubbing) return;
      dialPointY = NaN;
      dialHideTip();
      dialSyncOpen();
      dialRelease();
      dialPaintHover();
    });

    el.addEventListener("focusin", function (e) {
      var btn = e.target && e.target.closest && e.target.closest(".d-board-dial-dot");
      if (!btn) return;
      if (dialFocusedDot()) {
        dialDismissed = false;
        dialSyncOpen();
        dialPaintHover();
      }
      var idx = parseInt(btn.getAttribute("data-idx"), 10);
      if (!isNaN(idx)) dialShowTip(btn, idx);
    });

    el.addEventListener("focusout", function (e) {
      if (el.contains(e.relatedTarget)) return;
      dialHideTip();
      dialSyncOpen();
      dialPaintHover();
    });

    // Also when the legend is open by hover alone and the focus is elsewhere.
    doc.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !(dialOpen || dialOpening)) return;
      dialDismissed = true;
      dialClose();
    }, true);

    // Reading the board directly ends a hold; the pick's own scroll does not.
    function reading(e) {
      var col = dialHold && $("bcol");
      if (col && col.contains(e.target)) dialRelease();
    }
    ["wheel", "pointerdown", "touchstart"].forEach(function (type) {
      doc.addEventListener(type, reading, { capture: true, passive: true });
    });

    el.addEventListener("keydown", function (e) {
      if (!dialCards.length) return;
      var k = e.key, next = -1;
      if (k === "ArrowUp") next = Math.max(0, dialActive - 1);
      else if (k === "ArrowDown") next = Math.min(dialCards.length - 1, dialActive + 1);
      else if (k === "Home") next = 0;
      else if (k === "End") next = dialCards.length - 1;
      else if (k === "Escape") { dialHideTip(); return; }
      else return;
      e.preventDefault();
      dialDismissed = false;
      dialPointY = NaN;
      if ((next !== dialActive || k === "Home" || k === "End") && dialCards[next]) pick(next, k);
      else { dialRelease(); dialSyncOpen(); dialPaintHover(); }
    });

    el.addEventListener("wheel", function (e) {
      if (e.preventDefault) e.preventDefault();
      var dir = 0;
      if (!dialWheel && window.WsGallery && window.WsGallery.RailWheel) {
        dialWheel = new window.WsGallery.RailWheel();
      }
      if (dialWheel) {
        dir = dialWheel.wheel({ dy: +e.deltaY || 0, deltaMode: e.deltaMode || 0, now: Date.now() });
      } else {
        dir = e.deltaY > 0 ? 1 : e.deltaY < 0 ? -1 : 0;
      }
      if (!dir) return;
      var held = dialHold;
      dialHold = null;
      anchorStep(dir);
      if (held) dialFollow();
    }, { passive: false });

    function onScrubMove(e) {
      var sc = dialScrub;
      if (!sc || e.pointerId !== sc.id) return;
      if (!sc.moved) {
        if (Math.abs(e.clientY - sc.startY) <= 4) return;
        sc.moved = true;
        dialScrubbing = true;
        el.setAttribute("data-scrub", "1");
        try { el.setPointerCapture(sc.id); } catch (x) {}
        dialHideTip();
      }
      if (e.preventDefault) e.preventDefault();
      aim(sc, e);
      if (sc.raf) return;
      dialCancelFrame();
      if (typeof requestAnimationFrame === "function") sc.raf = requestAnimationFrame(dialFlushScrubFrame);
      else dialFlushScrubFrame();
    }

    function aim(sc, e) {
      if (typeof e.clientX === "number") sc.x = e.clientX;
      if (typeof e.clientY === "number") sc.y = e.clientY;
    }

    function onScrubUp(e) {
      if (!dialScrub || e.pointerId !== dialScrub.id) return;
      aim(dialScrub, e);
      dialEndScrub(true);
    }

    function onScrubCancel(e) {
      if (dialScrub && e.pointerId === dialScrub.id) dialEndScrub(false);
    }

    el.addEventListener("pointerdown", function (e) {
      if (dialScrub || !dialCards.length || (e.button !== undefined && e.button !== 0)) return;
      dialScrub = {
        id: e.pointerId,
        startY: e.clientY,
        x: NaN,
        y: NaN,
        frozenStart: dialWinStart,
        moved: false,
        raf: 0,
        target: -1,
        lastIdx: dialActive,
        picked: null
      };
    });

    doc.addEventListener("pointermove", onScrubMove);
    doc.addEventListener("pointerup", onScrubUp);
    doc.addEventListener("pointercancel", onScrubCancel);
  }

  function boardDialInit() {
    boardDialSync();
  }
