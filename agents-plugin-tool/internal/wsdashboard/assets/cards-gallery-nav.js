  // --- shared gallery strip/rail navigation controller -----------------------
  // Parameterized by axis ("horizontal" for #conv-strip, "vertical" for #bgal
  // .gal-rail): provides identical active-item auto-reveal inside overflow
  // containers, dominant-axis wheel stepping via G.RailWheel, keyboard
  // navigation (ArrowLeft/Right or ArrowUp/Down, Home, End, Enter), preview
  // hiding, and insertion-line drawing across both galleries.
  function createStripNav(cfg) {
    var horiz = cfg.axis === "horizontal";
    var wheel = new G.RailWheel(), revealSeq = 0, lineEl = null, bound = false;
    var prevKey = horiz ? "ArrowLeft" : "ArrowUp";
    var nextKey = horiz ? "ArrowRight" : "ArrowDown";

    function hidePreview() {
      if (cfg.hidePreview) cfg.hidePreview();
    }
    function reveal(dotEl) {
      var scrollEl = cfg.getScrollEl ? cfg.getScrollEl() : cfg.scrollEl;
      if (!scrollEl || !dotEl) return;
      if (cfg.canReveal && !cfg.canReveal()) return;
      var seq = ++revealSeq, epoch = mountEpoch;
      (window.wsReadPhase || function (f) { f(); })(function () {
        if (seq !== revealSeq || epoch !== mountEpoch || !opt) return;
        if (cfg.canReveal && !cfg.canReveal()) return;
        if (!dotEl.isConnected || !scrollEl.contains(dotEl)) return;
        var over = horiz ? (scrollEl.scrollWidth > scrollEl.clientWidth) : (scrollEl.scrollHeight > scrollEl.clientHeight);
        if (!over) return;
        var listBox = scrollEl.getBoundingClientRect(), dotBox = dotEl.getBoundingClientRect();
        if (!listBox || !dotBox || (horiz ? !dotBox.width : !dotBox.height)) return;
        var cur = horiz ? scrollEl.scrollLeft : scrollEl.scrollTop, next = cur;
        if (horiz) {
          if (dotBox.left < listBox.left) next += dotBox.left - listBox.left;
          else if (dotBox.right > listBox.right) next += dotBox.right - listBox.right;
        } else {
          if (dotBox.top < listBox.top) next += dotBox.top - listBox.top;
          else if (dotBox.bottom > listBox.bottom) next += dotBox.bottom - listBox.bottom;
        }
        if (next !== cur) (window.wsWritePhase || function (f) { f(); })(function () {
          if (seq !== revealSeq || epoch !== mountEpoch || !opt) return;
          if (horiz) scrollEl.scrollLeft = next; else scrollEl.scrollTop = next;
        });
      });
    }
    function onWheel(e) {
      // Wheel paging remains available during a drag so a held page/card can
      // reach another page; keyboard and automatic reveal keep their guards.
      var blocked = cfg.isWheelBlocked || cfg.isBlocked;
      if (blocked && blocked()) return;
      if (e.preventDefault) e.preventDefault();
      hidePreview();
      var dir = wheel.wheel({ dx: +e.deltaX || 0, dy: +e.deltaY || 0, deltaMode: e.deltaMode || 0, now: clock() });
      if (!dir) return;
      var slots = cfg.getSlots();
      if (!slots.length) return;
      var cur = cfg.getActiveIndex(slots);
      if (cur < 0) return;
      var next = Math.max(0, Math.min(slots.length - 1, cur + dir));
      if (next !== cur) cfg.onActivate(slots[next], dir);
      if (cfg.onWheelStep) cfg.onWheelStep(dir);
    }
    function onKeyDown(e) {
      if (cfg.isBlocked && cfg.isBlocked()) return;
      var target = e.target;
      if (!target || !target.closest || target.isContentEditable || target.closest("input, textarea, select, [contenteditable]")) return;
      var dot = cfg.matchDot ? cfg.matchDot(target) : null;
      if (!dot) return;
      if (e.key === "Enter") {
        if (cfg.onEnter) {
          e.preventDefault();
          hidePreview();
          cfg.onEnter(dot);
        }
        return;
      }
      var slots = cfg.getSlots(), last = slots.length - 1;
      if (last < 0) return;
      var i = cfg.getDotIndex(slots, dot);
      if (i < 0) {
        if (cfg.onExtraKey) cfg.onExtraKey(e, dot, slots);
        return;
      }
      var next;
      if (e.key === prevKey) next = Math.max(0, i - 1);
      else if (e.key === nextKey) next = Math.min(last, i + 1);
      else if (e.key === "Home") next = 0;
      else if (e.key === "End") next = last;
      else return;
      e.preventDefault();
      hidePreview();
      cfg.onActivate(slots[next], next < i ? -1 : 1);
      var nextDot = cfg.getDotEl(slots[next]);
      if (nextDot) {
        if (nextDot.focus) nextDot.focus({ preventScroll: true });
        reveal(nextDot);
      }
    }
    function setDropLine(px) {
      var railEl = cfg.getRailEl ? cfg.getRailEl() : cfg.railEl;
      if (typeof px !== "number" || !railEl) {
        if (lineEl) lineEl.style.display = "";
        return;
      }
      if (!lineEl) {
        lineEl = mk("span", cfg.lineClass || "gal-rail-drop-line");
        lineEl.setAttribute("aria-hidden", "true");
      }
      if (lineEl.parentNode !== railEl) railEl.appendChild(lineEl);
      if (horiz) lineEl.style.left = px + "px"; else lineEl.style.top = px + "px";
      lineEl.style.display = "block";
    }
    function bind() {
      var railEl = cfg.getRailEl ? cfg.getRailEl() : cfg.railEl;
      if (bound || !railEl) return;
      railEl.addEventListener("keydown", onKeyDown);
      railEl.addEventListener("wheel", onWheel, { passive: false });
      bound = true;
    }
    function unbind() {
      var railEl = cfg.getRailEl ? cfg.getRailEl() : cfg.railEl;
      if (bound && railEl) {
        railEl.removeEventListener("keydown", onKeyDown);
        railEl.removeEventListener("wheel", onWheel);
      }
      bound = false;
      revealSeq++;
      if (lineEl && lineEl.parentNode) lineEl.parentNode.removeChild(lineEl);
      lineEl = null;
      wheel = new G.RailWheel();
    }
    function reset() {
      wheel = new G.RailWheel();
      revealSeq++;
      setDropLine(null);
    }
    return { bind: bind, unbind: unbind, reset: reset, reveal: reveal, setDropLine: setDropLine };
  }

  // closePageWithConfirm closes a whole page/tab across either strip: cards
  // with async closing hooks (e.g. running terminals) confirm sequentially so
  // single-slot wsConfirm never drops the second prompt; cancelling stops, and
  // once every confirmation succeeds any remaining non-asking leaves close/unpin.
  function closePageWithConfirm(refs, opener, closeImmediate, closeRemainder) {
    var epoch = mountEpoch, owner = opt;
    var ask = cards.filter(function (c) { return c.k.closing && refs.indexOf(refOf(c)) >= 0; });
    if (!ask.length) { closeImmediate(); return; }
    var askRefs = Object.create(null);
    ask.forEach(function (c) { askRefs[refOf(c)] = true; });
    var rest = refs.filter(function (r) { return !askRefs[r]; });
    var stopped = false;
    return ask.reduce(function (chain, c) {
      return chain.then(function () {
        if (stopped || c.disposed || epoch !== mountEpoch || owner !== opt) return;
        return Promise.resolve(c.k.closing(c, opener)).then(function (go) {
          if (epoch !== mountEpoch || owner !== opt || c.disposed) { stopped = true; return; }
          if (go === false) { stopped = true; return; }
          if (go !== "pending" && !c.disposed) c.close();
        });
      });
    }, Promise.resolve()).then(function () {
      if (!stopped && epoch === mountEpoch && owner === opt && rest.length && closeRemainder) closeRemainder(rest);
    });
  }

  // --- spring-loaded rail dots -----------------------------------------------
  // While a drag runs, a rail dot hovered SPRING_MS (WsGallery.Hover) shows
  // its page, so the drag can go on to a pane's zone or into +; the dot
  // carries .spring meanwhile. A drop before then keeps the dot's own drop
  // (+ docks on a new page, a page's dot appends, ⌂ undocks). The dot of
  // the page shown never springs.
  var hover = new G.Hover(), springT = 0;
  function spring(hit) {
    var el = hit && hit.el.classList.contains("gal-dot") && !hit.el.classList.contains("sys") && !hit.el.classList.contains("global") && hit.pos !== curPos() ? hit.el : null;
    if (el === hover.target) return;
    unspring();
    if (!el) return;
    hover.over(el, clock());
    el.classList.add("spring");
    if (window.WsGalPreview && window.WsGalPreview.springStart) window.WsGalPreview.springStart(el, G.C.SPRING_MS);
    springT = setTimeout(sprung, G.C.SPRING_MS);
  }
  function unspring() {
    clearTimeout(springT);
    springT = 0;
    if (hover.target) hover.target.classList.remove("spring");
    hover.clear();
    if (window.WsGalPreview && window.WsGalPreview.springStop) window.WsGalPreview.springStop();
  }
  // sprung fires the hover: the page shows, and the drop under the
  // pointer is read again (over otherwise runs on a pointer move only).
  function sprung() {
    springT = 0;
    var el = hover.target, now = clock();
    if (!el) return;
    if (!hover.fire(now)) { springT = setTimeout(sprung, Math.max(1, hover.since + hover.ms - now)); return; }
    el.classList.remove("spring");
    if (!dg || !dg.on) return;
    if (window.WsGalPreview && window.WsGalPreview.sprung) window.WsGalPreview.sprung(el);
    show(+el.getAttribute("data-pos"));
    over(dg.x, dg.y);
  }

  // --- the boundary bounce-snap gate -----------------------------------------
  // A wheel event over the page shown (or, in the narrow view, over the
  // Main Board on Page 0) runs through WsGallery.Gate: past the scroll
  // limit of the pane under the pointer it charges tension toward the
  // adjacent page (a rubber band on the page, a pill with the target and
  // its percentage, the target's dot marked), flips there at 100%, and
  // springs back when idle; momentum and an edge with no page past it get
  // the damped micro-bounce. One timer asks the gate to settle (gate.due).
  // Wheel only: touch scrolling never charges it.
  // gateIn is the one input object every event refills (no allocation per
  // event); nb the neighbors of the model nbOf in the view nbNarrow.
  var gate = new G.Gate(), gateT = 0, pullEl = null, pullDot = null, pills = null, homeEl = null, homeScr = null;
  var gateIn = { dy: 0, now: 0, canUp: false, canDown: false, prev: null, next: null }, nb = null, nbOf = null, nbNarrow = null;
  // OWN is what takes its own wheel events: a terminal, a non-doc-frame
  // iframe, a canvas or media, a maximized sheet, and the bodies of terminal
  // and web cards (a preview card's body is an ordinary scroller; its frames
  // and media are OWN themselves; a topic's .doc-frame forwards its wheel to
  // the gate).
  var OWN = '.xterm, .tm-host, .d-tm-cvp, iframe:not(.doc-frame), canvas, video, embed, object, [data-max], [data-max] *, .bcard:is([data-kind="terminal"], [data-kind="web"]) > .bc-in > .bc-body';
  var PANE_BODY = ':scope > section.topic > .gal-pbody, :scope > .bcard > .bc-in > .bc-body';
  function reach(s, dy) {
    return dy > 0 ? s.scrollTop + s.clientHeight < s.scrollHeight - G.C.EPS : s.scrollTop > G.C.EPS;
  }
  // canScroll tells whether a wheel by dy over t still scrolls natively:
  // the scrollers from t up to bound (both included; the pane, else the
  // page or the view, or on Page 0 the board's scroller) are asked
  // nearest first, as the browser chains the scroll, and a scroller at
  // its limit whose overscroll behavior contains it ends the chain. Only
  // an element that overflows pays for its computed style. With no
  // scroller on the way, fall (the pane's body, the board's scroller)
  // answers.
  function canScroll(t, bound, dy, fall) {
    var any = false, top = doc.scrollingElement;
    for (var n = t; n && n.nodeType === 1; n = n.parentNode) {
      if (n.scrollHeight - n.clientHeight > G.C.EPS) {
        var cs = n === top ? null : getComputedStyle(n);
        if (!cs || /auto|scroll/.test(cs.overflowY)) {
          any = true;
          if (reach(n, dy)) return true;
          if (cs && /contain|none/.test(cs.overscrollBehaviorY)) return false;
        }
      }
      if (n === bound || n === top) break;
    }
    return !any && !!fall && reach(fall, dy);
  }
  // gateWheelInput runs a wheel delta (from a native WheelEvent or a
  // forwarded doc-frame wheel message) through the gate; home: it comes from
  // the narrow view's Main Board. The scroller is the nearest one under the
  // pointer that still scrolls that way, within its pane or, on Page 0,
  // within the board's scroller (canScroll). Predominantly horizontal swipes,
  // events inside OWN widgets, or anything while the overview runs never
  // charge.
  // Zone owners may disable boundary paging while retaining strip navigation.
  // Conversation history always owns its wheel input, independent of policy.
  var contentWheelPolicy = { board: true, conversation: false };
  function gateWheelInput(target, rawDy, rawDx, deltaMode, home, prevent, policy) {
    if (target && target.closest && target.closest("#convo-shell, #convo")) return;
    var zone = target && target.closest && target.closest("#conv-gal") ? "conversation" : "board";
    if ((policy || contentWheelPolicy)[zone] === false) return;
    if (overviewOn || !lay || !target || !target.closest) return;
    var narrow = !!lay.narrow, pos = curPos();
    if (home ? pos >= 0 || (galEl && galEl.contains(target)) : pos < 0) return;
    var dy = +rawDy || 0, dx = +rawDx || 0;
    var scale = deltaMode === 1 ? 40 : deltaMode === 2 ? 800 : 1;
    dy *= scale;
    dx *= scale;
    if (Math.abs(dx) > Math.abs(dy) * 1.15) return;
    if (target.closest(OWN)) return;
    var bound, fall = null, can;
    if (home) {
      // Resolved at the first wheel after a paint, not in the paint's writes.
      if (!homeScr && homeEl) homeScr = scroller(board) || doc.scrollingElement;
      if (!homeScr) return;
      var panel = target.closest("section.topic[data-topic], .bcard[data-card]");
      bound = panel || homeScr;
      can = panel ? canScroll(target, panel, dy, null) : false;
      if (!can) {
        var anchor = window.WsBoardAnchor, list = anchor && anchor.cards ? anchor.cards() : [];
        var first = list.length ? list[0] : null, last = list.length ? list[list.length - 1] : null;
        if (dy < 0) {
          can = (first && first.hasAttribute && first.hasAttribute("data-wb-offwindow")) || reach(homeScr, dy);
        } else if (last && last.hasAttribute && last.hasAttribute("data-wb-offwindow")) {
          can = true;
        } else if (reach(homeScr, dy)) {
          if (!last || (panel && panel !== last)) can = true;
          else {
            var more = board && board.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])");
            var colRect = homeScr.getBoundingClientRect();
            if (more && (!more.hasAttribute || !more.hasAttribute("data-wb-offwindow")) && more.getBoundingClientRect().bottom > colRect.bottom + G.C.EPS) can = true;
            else can = last.getBoundingClientRect().bottom > colRect.bottom + G.C.EPS;
          }
        }
      }
    } else {
      bound = target.closest(".gal-pane, .gal-page") || viewEl;
      if (bound && bound.classList.contains("gal-pane")) fall = bound.querySelector(PANE_BODY);
      can = canScroll(target, bound, dy, fall);
    }
    var w = gateIn;
    nb = G.neighbors(gal, pos, narrow, globalCount()); nbOf = gal; nbNarrow = narrow;
    w.dy = dy;
    w.now = clock();
    w.canUp = dy < 0 && can;
    w.canDown = dy > 0 && can;
    w.prev = nb.prev;
    w.next = nb.next;
    var r = gate.wheel(w);
    if (r.kind === "none") return;
    if (r.kind === "pass") { if (r.reset) pullOff(); gateArm(); return; }
    if (prevent) prevent();
    var el = home ? board : pageElAt(pos), to = pos + (r.dir || 0);
    if (r.kind === "reset") pullOff();
    else if (r.kind === "micro") pullShow(el, r.dir, r.shift, 0, "damped", wsT(r.edge ? "js.pins.edge" : "js.pins.wait"), null);
    else if (r.kind === "pull") pullShow(el, r.dir, r.shift, r.pct, r.ready ? "ready" : "", pullName(to) + " (" + Math.round(r.pct * 100) + "%)", to);
    else if (r.kind === "flip") { pullOff(); show(to, r.dir); }
    gateArm();
  }
  // gateWheel runs native wheel event e through the gate; an event that a
  // widget took (defaultPrevented) or a pinch (ctrlKey) never charges.
  function gateWheel(e, home) {
    viewCancel(e.target);
    if (e.defaultPrevented || e.ctrlKey || e.metaKey) return;
    gateWheelInput(e.target, e.deltaY, e.deltaX, e.deltaMode, home, function () { e.preventDefault(); });
  }
  // onFrameWheel handles passive wheel deltas forwarded from a topic's
  // .doc-frame iframe (which cannot bubble across the iframe boundary).
  function onFrameWheel(frame, dy, dx, mode) {
    viewCancel(frame);
    if (!frame || !frame.isConnected) return false;
    if (galEl && galEl.contains(frame)) {
      var activePage = pageElAt(curPos());
      if (!activePage || !activePage.contains(frame)) return false;
      gateWheelInput(frame, dy, dx, mode || 0, false, null);
      return true;
    }
    if (homeEl && homeEl.contains(frame)) {
      gateWheelInput(frame, dy, dx, mode || 0, true, null);
      return true;
    }
    return false;
  }
  function pullName(p) {
    var b = dotEls[dotKey(p)];
    return p === gal.pages.length ? G.PLUS : b ? (b.title || b.getAttribute("aria-label") || "") : "";
  }
  function gateArm() {
    clearTimeout(gateT);
    gateT = 0;
    var d = gate.due();
    if (d !== null) gateT = setTimeout(gateTick, Math.max(0, d - clock()) + 1);
  }
  function gateTick() {
    gateT = 0;
    if (gate.tick(clock())) pullOff(); else gateArm();
  }
  function pillEls() {
    if (!pills) pills = [-1, 1].map(function (dir) {
      var p = mk("div", "gal-pullpill " + (dir > 0 ? "bottom" : "top")), txt = mk("div", "gal-pulltxt"), track = mk("div", "gal-pulltrack"), fill = mk("div", "gal-pullfill");
      p.setAttribute("aria-hidden", "true");
      track.appendChild(fill);
      p.appendChild(txt);
      p.appendChild(track);
      return { el: p, txt: txt, fill: fill };
    });
    pills.forEach(function (p) { if (p.el.parentNode !== viewEl) viewEl.appendChild(p.el); });
    return pills;
  }
  // pullShow draws a pull or a micro-bounce on el (the page shown, or the
  // Main Board): el shifts shift px against dir (its translate, apart
  // from the slides' transform; none for reduced motion), the pill on
  // dir's side reads text over pct, state "damped" or "ready" (else
  // none), and the dot of the page at target (null: none) is marked.
  function pullShow(el, dir, shift, pct, state, text, target) {
    if (pullEl && pullEl !== el) pullOff();
    pullEl = el;
    el.setAttribute("data-gal-pull", "");
    el.style.translate = calm() ? "" : "0 " + (-dir * shift).toFixed(1) + "px";
    var ps = pills || pillEls(), p = ps[dir > 0 ? 1 : 0], q = ps[dir > 0 ? 0 : 1], t = (dir > 0 ? "↓ " : "↑ ") + text, f = "scaleX(" + (Math.round(pct * 100) / 100) + ")";
    q.el.classList.remove("lit", "ready", "damped");
    p.el.classList.add("lit");
    p.el.classList.toggle("damped", state === "damped");
    p.el.classList.toggle("ready", state === "ready");
    if (p.txt.textContent !== t) p.txt.textContent = t;
    if (p.fill.style.transform !== f) p.fill.style.transform = f;
    var d = target === null ? null : dotEls[dotKey(target)] || null;
    if (pullDot === d) return;
    if (pullDot) pullDot.classList.remove("pull-target");
    pullDot = d;
    if (d) d.classList.add("pull-target");
  }
  // pullOff springs a pull or a micro-bounce back (the stylesheet's
  // transition) and hides the pills and the dot mark.
  function pullOff() {
    if (pullEl) {
      pullEl.removeAttribute("data-gal-pull");
      pullEl.style.translate = "";
      pullEl = null;
    }
    if (pills) pills.forEach(function (p) { p.el.classList.remove("lit", "ready", "damped"); });
    if (pullDot) pullDot.classList.remove("pull-target");
    pullDot = null;
  }
  // homeWheel listens for the gate on the board's column while the narrow
  // view has a docked page (with none the gate is inert there, and the
  // wide view's board never pages), so the board's own scrolling carries
  // no blocking wheel listener otherwise.
  function onHomeWheel(e) { gateWheel(e, true); }
  function homeWheel(on) {
    var col = on && board ? doc.getElementById("bcol") || board.parentNode : null;
    if (col) homeScr = null;
    if (col === homeEl) return;
    if (homeEl) homeEl.removeEventListener("wheel", onHomeWheel);
    homeEl = col;
    if (col) col.addEventListener("wheel", onHomeWheel, { passive: false });
  }
  // canFitFourCol activates the 4-column layout (rail + stage + always-open
  // gallery column) iff !tabs, viewport >= WIDE (1600px), and the stage
  // beside the live left rail leaves spare right width for a column as wide
  // as the board (the grid at its default width, since the board is no
  // longer user-resized). Below that the three-column layout stays: the
  // 34px rail strip on #bcol pages the gallery over the board. Opening room
  // by collapsing the left rail (readRailReserve) can promote it.
  function canFitFourCol(vw, tabs) {
    if (tabs || !(vw >= G.C.WIDE)) return false;
    var gap = 8, stageW = vw - 32 - readRailReserve();
    var split = !!(opt && (opt.split || (board && board.closest && board.closest(".dgrid.live, .dgrid.history"))));
    var worktree = !!(board && board.closest && board.closest(".dgrid.worktree"));
    var gridW, boardW;
    if (worktree) {
      gridW = 1300;
      boardW = (gridW - gap) * 7 / 12;
    } else if (!split) {
      boardW = gridW = 900;
    } else {
      gridW = 1300;
      boardW = (gridW - gap) * 7 / 12;
    }
    return stageW - gridW - gap >= boardW;
  }
  // isFourCol tells whether Band 4 (true 4-column mode) is active for the
  // current viewport and layout mode, matching WsGallery.layout's exact rule.
  function isFourCol() {
    if (!opt || !board) return false;
    var m = opt.mode ? opt.mode() : null, vw = m ? +m.width || 0 : 0, tabs = !!(m && m.tabs);
    return !tabs && vw >= G.C.WIDE && canFitFourCol(vw, tabs);
  }
  // relayout asks the page what it shows (opt.mode: its width and whether
  // the layout menu shows one column at a time), maps that to the
  // gallery's shape (WsGallery.layout, plus pages and dragging) and tells
  // the page when it changes (opt.layout).
  function relayout() {
    if (!opt || !galEl) return;
    var m = opt.mode ? opt.mode() : null, vw = m ? +m.width || 0 : 0, tabs = !!(m && m.tabs);
    var n = gal.pages.length, drag = !!(dg && dg.on);
    var s = G.layout({ width: vw, tabs: tabs, fourCol: canFitFourCol(vw, tabs), pages: n, dragging: drag });
    s.pages = n;
    s.dragging = drag;
    var changed = !(lay && lay.narrow === s.narrow && lay.column === s.column && lay.overlay === s.overlay && lay.rail === s.rail && !lay.empty === !s.empty && !lay.pages === !n && lay.dragging === drag);
    applyBgalWidth(vw);
    if (changed) {
      lay = s;
      paintGallery();
      if (opt.layout) opt.layout(s);
    }
    applyConvo();
    if (lay && lay.narrow && opt.placeNarrow) opt.placeNarrow();
    if (changed) notifyGalChange("layout");
  }
  // decorate gives every topic on the board a pin button in its title bar,
  // before the note pen, pressed while the topic is docked, and the
  // maximize button and its back button right of the pin; a docked topic's
  // body is wrapped in its pane's scroller (wrapTopic), any other topic's
  // is not. A board update brings a changed topic's bar anew (a new
  // section, or the old one with the new bar's content), so this runs
  // after every settle, and draws a large topic or panel large again on the
  // node that now stands for it.
