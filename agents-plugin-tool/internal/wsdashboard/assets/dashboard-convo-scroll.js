    function compensate() {
      if (!convo) return false;
      var p = compensatePlan(false, snap());
      return p ? applyPlan(p) : false;
    }
    function compensateNow(abs) {
      if (!convo) return null;
      var s = snap();
      var p = compensatePlan(abs, s);
      if (p) return applyPlan(p) ? p.after : s.top;
      return s.top;
    }
    function queueComp() {
      if (compFrame || mode !== READING) return;
      compFrame = -1;
      var ep = epoch;
      wsReadPhase(function () {
        if (ep !== epoch || compFrame !== -1) return;
        compFrame = 0;
        var p = compensatePlan(false, snap());
        if (p) queueScroll(p);
      }, { owner: jobOwner, key: "comp" });
    }
    function queueCapture() {
      if (capFrame) return;
      capFrame = -1;
      var ep = epoch;
      wsReadPhase(function () {
        if (ep !== epoch || capFrame !== -1) return;
        capFrame = 0;
        // An earlier wheel read can still be queued when the page lands.
        // Preserve the body until the date write. Compensation includes input.
        if (anchor && anchor.olderKey && anchor.olderKey === convoOlderAnchorKey) return;
        if (mode === READING && now() >= anchorUntil) captureWith(null, snap());
      }, { owner: jobOwner, key: "capture" });
    }
    function firstPlaced(el) {
      for (; el; el = el.nextElementSibling) if (placed(el)) return el;
      return null;
    }
    // A swap or merge is about to change the DOM: remember how to put it back.
    function captureAnchor(olderBox) {
      if (olderBox && mode === READING && shown()) {
        // While the oldest date is visible, pick can stop at the row or
        // the date itself. Resize must follow the body when the date moves
        // to the prepended page, retaining the usual keyed fallbacks.
        var y = edge(), row = olderBox.firstElementChild;
        // A hidden mail or tool marker can own the cursor but never the date.
        while (row && (!row.getAttribute("data-entry") || shut(row) || !sized(row))) row = row.nextElementSibling;
        var date = row && convoDateHeaderOf(row);
        if (date && date.getBoundingClientRect().bottom > y) {
          var child = firstPlaced(date.nextElementSibling);
          // A date wrapper disappears on unwrap. A joined topic loses its
          // bar and changes padding. Only their inner content stays put.
          if (child && child.classList.contains(CONVO_DATE_BODY_CLASS)) {
            child = firstPlaced(child.firstElementChild);
          } else if (child && child.classList.contains("wbupdate-topic")) {
            var body = childByClass(child, "wbupdate-rows");
            if (body) child = firstPlaced(body.firstElementChild) || child;
          }
          if (child) {
            var key = row.getAttribute("data-entry");
            anchor = { top: convo.scrollTop, refs: refs(child, y), olderKey: key };
            return { m: mode, olderKey: key };
          }
        }
      }
      if (mode === READING && !anchor && convo) capture(null);
      return { m: mode };
    }
    function restoreAnchor(tok, sync) {
      if (!tok || !convo) return;
      if (mode === FOLLOW) {
        // Boot owns a phased geometry snapshot; ordinary swaps must pin before paint.
        if (sync && !(typeof swapBoot !== "undefined" && swapBoot)) pin(); else queuePin();
      }
      else if (mode === READING) { if (sync) compensate(); else queueComp(); }
      queueBtn();
    }
    // Put el at offset off from the viewport top, as a reading position.
    function place(el, off) {
      if (typeof swapBoot !== "undefined" && swapBoot) return placePhased(el, off);
      if (!convo || !el || !shown()) return false;
      if (mode === JUMPING) { globalThis.clearTimeout(jumpTimer); jumpTimer = 0; }
      setModeNow(READING);
      pendingReadTop = null;
      var s = snap(), y = edge();
      anchor = { top: s.top, refs: refs(el, y) };
      if (!anchor.refs.length) { anchor = null; lastTop = s.top; queueBtn(); return true; }
      anchor.refs[0].off = off;
      var p = compensatePlan(true, s);
      var changed = p ? applyPlan(p) : false;
      lastTop = changed ? lastTop : s.top;
      queueBtn();
      return true;
    }
    // The pane was hidden and shown: its offset was lost, its anchor was not.
    function revealed() {
      if (!shown()) return;
      var s0 = snap(), top = s0.top;
      if (mode === FOLLOW) {
        if (pin()) top = lastTop;
      } else if (mode === READING && anchor) {
        var c = compensateNow(true);
        if (c !== null) top = c;
      }
      lastTop = top;
      if (mode === READING && (pendingReadTop !== null || s0.max - top <= NEAR)) queueRest(); // rest() gave up while hidden
      queueBtn();
    }
    // --- JUMPING --------------------------------------------------------------
    function armJump(ms) {
      globalThis.clearTimeout(jumpTimer);
      var ep = epoch, gen = jumpGen, arm = ++jumpArm;
      jumpTimer = globalThis.setTimeout(function () {
        if (ep !== epoch || gen !== jumpGen || arm !== jumpArm) return;
        endJumpPhased();
      }, Math.max(0, Math.min(ms, jumpEnd - now())));
    }
    function endJump() {
      globalThis.clearTimeout(jumpTimer); jumpTimer = 0;
      if (mode !== JUMPING) return;
      setModeNow(READING); anchor = null;
      var s = snap();
      if (shown() && s.gap <= NEAR) toFollow(); else { queueCapture(); queueBtn(); }
    }
    // Scrollend and the idle fallback are passive: read and transition in the
    // scheduler read pass instead of forcing geometry in the event or timer.
    function endJumpPhased() {
      globalThis.clearTimeout(jumpTimer); jumpTimer = 0;
      var ep = epoch, gen = jumpGen;
      wsReadPhase(function () {
        if (ep !== epoch || gen !== jumpGen || mode !== JUMPING) return;
        globalThis.clearTimeout(jumpTimer); jumpTimer = 0;
        stateMode(READING); anchor = null;
        var s = snap();
        if (shown() && s.gap <= NEAR) toFollowPhased(s);
        else { queueCapture(); queueBtnFor(s); }
      }, { owner: jobOwner, key: "jump-end" });
    }
    // opts is a block string or { block, instant }: instant is a restore (a
    // replayed or deferred session-return jump), which lands now instead of
    // travelling the pane for seconds.
    function jump(target, opts) {
      if (!convo || !target || typeof target.scrollIntoView !== "function") return false;
      var block = typeof opts === "string" ? opts : opts && opts.block;
      var smooth = !(opts && opts.instant) && !(typeof reducedMotion === "function" && reducedMotion());
      jumpGen++;
      setModeNow(smooth ? JUMPING : READING);
      pendingReadTop = null;
      anchor = null;
      target.scrollIntoView({ block: block || "center", behavior: smooth ? "smooth" : "instant" });
      if (smooth) { jumpEnd = now() + 2500; armJump(500); } else queueCapture();
      queueBtn();
      return true;
    }
    // Sending, or the jump-to-bottom button: follow again, now.
    function follow() {
      if (mode === JUMPING) { globalThis.clearTimeout(jumpTimer); jumpTimer = 0; }
      setModeNow(FOLLOW); anchor = null; anchorUntil = 0;
      if (typeof swapBoot !== "undefined" && swapBoot) { pinPhased(); queueBtn(); }
      else { pin(); syncBtn(); }
    }
    // --- jump-to-bottom capsule ----------------------------------------------
    function setBtn(show) {
      show = !!show;
      if (show === btnShown) return;
      btnShown = show;
      if (!btn) return;
      btn.classList.toggle("is-shown", show);
      btn.setAttribute("aria-hidden", show ? "false" : "true");
      btn.tabIndex = show ? 0 : -1;
    }
    // btnWanted only reads; setBtn is its write.
    function btnWanted() {
      if (mode === FOLLOW || pendingReadTop !== null || !shown()) return false;
      return convo.scrollHeight - convo.clientHeight > REARM && gap() > NEAR;
    }
    function btnWantedFrom(s) {
      if (mode === FOLLOW || pendingReadTop !== null || !shown()) return false;
      return s.sh - s.ch > REARM && s.gap > NEAR;
    }
    function syncBtn() {
      if (!btn || !convo) return;
      setBtn(btnWanted());
    }
    function queueBtnFor(s) {
      if (!btn || !convo) return;
      var show = btnWantedFrom(s);
      if (show === btnShown) return;
      var ep = epoch;
      wsWritePhase(function () { if (ep === epoch) setBtn(show); }, { owner: jobOwner, key: "btn" });
    }
    // Scroll-driven: read in the layout scheduler's read pass and toggle in
    // its write pass, so a scroll never forces a layout of its own.
    function queueBtn() {
      if (!btn || !convo || btnFrame) return;
      btnFrame = -1;
      var ep = epoch;
      wsReadPhase(function () {
        if (ep !== epoch || btnFrame !== -1) return;
        btnFrame = 0;
        if (!btn || !convo) return;
        var show = btnWanted();
        var ep2 = epoch;
        wsWritePhase(function () { if (ep2 === epoch && btn) setBtn(show); }, { owner: jobOwner, key: "btn" });
      }, { owner: jobOwner, key: "btn-read" });
    }
    // --- events ---------------------------------------------------------------
    // One passive scroll read pass: all decisions share the same snapshot and
    // any offset write is planned from it (no read after a write).
    function readScroll() {
      if (!shown()) return;
      var s = snap(), t = s.top, prev = lastTop, g = s.gap, max = s.max;
      var clamped = max < lastMax && t >= max - NEAR, resized = s.ch !== lastClient;
      lastTop = t;
      if (mode === JUMPING) { armJump(160); queueBtnFor(s); return; }
      if (own(t)) { queueBtnFor(s); return; }
      if (mode === FOLLOW) {
        // A pending pin means a swap or disclosure changed the layout. The
        // browser can clamp at an intermediate layout, then report the scroll
        // after the content has already grown past that intermediate bottom.
        if (t < prev - 0.5) {
          if (pinFrame || clamped || resized) queuePin();
          else if (g > NEAR) toReadingPhased(false, s);
        }
      } else if (g <= NEAR && t < prev - 0.5) {
        // Upward onto the bottom is a shrink's clamp, not the reader: keep the
        // position they left and let the anchor put it back.
        lastTop = prev; queueComp(); queueRest();
      } else if (g <= NEAR || (g <= REARM && t > prev)) {
        toFollowPhased(s);
      } else {
        if (pendingReadTop !== null && !clamped && !resized && t < pendingReadTop - NEAR) pendingReadTop = null;
        queueCapture();
      }
      markFrom(s);
      queueBtnFor(s);
    }
    function onScrollIntent() {
      if (!convo) return;
      var ep = epoch;
      wsReadPhase(function () {
        if (ep !== epoch) return;
        readScroll();
      }, { owner: jobOwner, key: "scroll" });
    }
    function onResize() {
      if (shown()) {
        var s = snap();
        canScroll = s.sh > s.ch;
        markFrom(s);
        if (mode === FOLLOW) pin();
        else if (mode === READING) {
          if (canScroll) {
            var top = compensateNow(false);
            if ((top === null ? s.top : top) >= s.max - NEAR) queueRest();
          } else toFollow();
        }
      }
      queueBtn();
    }
    // An inner scroller that can still go up takes the wheel itself.
    function inner(t) {
      for (var n = t; n && n !== convo; n = n.parentNode) if (n.scrollHeight > n.clientHeight && n.scrollTop > 0) return true;
      return false;
    }
    function typing(t) { return !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName || "")); }
    function release() {
      if (!pressed) return;
      pressed = false; onBar = false;
      settle();
    }
    // A ResizeObserver over everything whose height moves the content. The two
    // regions are display:contents (no box, no resize events), so their element
    // children are watched instead, kept in step as swaps replace them.
    function watch(cb, removed) {
      if (!window.ResizeObserver) return null;
      var obs = new ResizeObserver(cb), seen = new Set(), ids = ["r-entries", "r-convlive"];
      function sync(records) {
        var want = new Set([convo, deps.$("mmwbox"), deps.$("qcbox"), deps.$("apbox")]);
        ids.forEach(function (id) {
          var r = deps.$(id);
          if (!r) return;
          want.add(r);
          Array.prototype.forEach.call(r.children, function (c) { want.add(c); });
        });
        want.delete(null); want.delete(undefined);
        seen.forEach(function (el) { if (!want.has(el)) obs.unobserve(el); });
        want.forEach(function (el) { if (!seen.has(el)) obs.observe(el); });
        seen = want;
        // A removal resizes nothing that is observed: the nodes are gone.
        if (removed && records && records.some(function (m) { return m.removedNodes && m.removedNodes.length; })) removed();
      }
      sync();
      if (window.MutationObserver) {
        var mo = new MutationObserver(sync);
        ids.forEach(function (id) { var r = deps.$(id); if (r) mo.observe(r, { childList: true }); });
      }
      return obs;
    }
    function onRemoved() {
      if (!shown()) return;
      if (mode === READING) queueComp(); else if (mode === FOLLOW) queuePin();
    }
    // reset drops the reading anchor, every queued frame and timer, and a
    // press in progress, and follows again: a session swap
    // (dashboard-session-reset.js) starts the next session at its bottom,
    // as a load does. The listeners stay: #convo itself is kept.
    function reset() {
      epoch++;
      if (window.wsLayoutScheduler && window.wsLayoutScheduler.cancelOwner) window.wsLayoutScheduler.cancelOwner(jobOwner);
      cancelGlide();
      pinFrame = compFrame = capFrame = btnFrame = 0;
      globalThis.clearTimeout(restTimer); globalThis.clearTimeout(jumpTimer);
      restTimer = jumpTimer = 0;
      phasedTop = null; phasedPin = false;
      pinClearPending = false;
      anchor = null; anchorUntil = 0; expect = []; pendingReadTop = null;
      modeWriteHandle = null; modeFollowPending = false;
      pressed = onBar = false; touchY = null;
      if (!convo) return;
      setModeNow(FOLLOW);
      // The ended session has no scroll snapshot to keep. Boot measures the
      // new conversation; a reset must not queue a read of the old layout.
      lastTop = 0;
    }
    // pinPhased pins as pin does, its reads in the read phase and its write
    // in the write phase: a swap's boot pins the new conversation without
    // a layout of its own.
    function pinPhased() {
      if (phasedPin) return;
      phasedPin = true;
      var ep = epoch;
      wsReadPhase(function () {
        if (ep !== epoch) return;
        phasedPin = false;
        if (mode !== FOLLOW || !shown() || onBar) return;
        var s = snap();
        markFrom(s);
        var before = s.top, top = s.max;
        lastTop = before;
        phasedTop = top;
        wsWritePhase(function () {
          if (phasedTop === top) phasedTop = null;
          if (ep !== epoch) return;
          if (mode !== FOLLOW || Math.abs(top - before) < 1) return;
          convo.scrollTop = top;
          expect.push({ top: top, at: now() });
          if (expect.length > 8) expect.shift();
          lastTop = top;
          api.last = "pin";
        }, { owner: jobOwner, key: "pin-phased-write", scrollOnly: true });
      }, { owner: jobOwner, key: "pin-phased" });
    }
    function placePhased(el, off) {
      if (!convo || !el) return false;
      if (mode === JUMPING) { globalThis.clearTimeout(jumpTimer); jumpTimer = 0; }
      // Mode and its attribute belong to the boot's initial writes, before
      // anyone measures; a queued follow pin then sees READING and yields.
      setModeNow(READING);
      pendingReadTop = null;
      var ep = epoch;
      function fallback() {
        if (ep !== epoch) return;
        mode = FOLLOW; pendingReadTop = null; anchor = null;
        wsWritePhase(function () {
          if (ep === epoch && mode === FOLLOW && convo && convo.setAttribute) convo.setAttribute("data-scroll", FOLLOW);
        }, { owner: jobOwner, key: "mode" });
        pinPhased();
      }
      wsReadPhase(function () {
        if (ep !== epoch) return;
        if (!shown()) { fallback(); return; }
        var s = snap(), y = edge(), before = s.top;
        anchor = { top: before, refs: refs(el, y) };
        if (!anchor.refs.length) { fallback(); return; }
        anchor.refs[0].off = off;
        var ref = find(anchor);
        if (!ref) { anchor = null; queueCapture(); return; }
        var delta = topOf(ref) - y - ref.off;
        var top = Math.max(0, Math.min(s.max, before + delta));
        // Rebase every fallback reference by the known movement, as place()
        // does after its synchronous write, without measuring again.
        anchor.top = top;
        anchor.refs.forEach(function (r) { r.off = resolve(r) ? topOf(r) - y - (top - before) : NaN; });
        phasedTop = top;
        wsWritePhase(function () {
          if (phasedTop === top) phasedTop = null;
          if (ep !== epoch) return;
          if (mode !== READING) return;
          if (Math.abs(top - before) >= 1) {
            convo.scrollTop = top;
            expect.push({ top: top, at: now() });
            if (expect.length > 8) expect.shift();
            lastTop = top;
            api.last = "anchor";
          }
          queueBtn();
        }, { owner: jobOwner, key: "place-phased-write" });
      }, { owner: jobOwner, key: "place" });
      return true;
    }
    Object.assign(api, {
      glideToBottom: glideToBottom, finishGlide: finishGlide,
      watch: watch, mode: function () { return mode; }, following: function () { return mode === FOLLOW; }, shown: shown,
      atBottom: function () { return gap() <= REARM; }, set: function (top, why) {
        if (!convo || mode === JUMPING) return false;
        var p = makePlan(snap(), top, why);
        return p ? applyPlan(p) : false;
      }, pin: pin, queuePin: queuePin, follow: follow, jump: jump,
      captureAnchor: captureAnchor, restoreAnchor: restoreAnchor, place: place, revealed: revealed, syncBtn: syncBtn, queueBtn: queueBtn,
      reset: reset, pinPhased: pinPhased, placePhased: placePhased,
      plannedTop: function () { return phasedTop !== null ? phasedTop : convo ? convo.scrollTop : 0; }
    });
    if (!convo) return api;
    if (!(typeof swapBoot !== "undefined" && swapBoot)) mark();
    var P = { passive: true };
    convo.addEventListener("wheel", function (e) {
      if (mode === JUMPING) endJump();
      if (e && e.deltaY < 0 && canScroll && !inner(e.target)) toReading(!e.deltaMode && e.deltaY >= -NEAR);
    }, P);
    convo.addEventListener("touchstart", function (e) {
      if (mode === JUMPING) endJump();
      touchY = e && e.touches && e.touches.length ? e.touches[0].clientY : null;
    }, P);
    convo.addEventListener("touchmove", function (e) {
      var y = e && e.touches && e.touches.length ? e.touches[0].clientY : null;
      if (y !== null && touchY !== null && y > touchY + 1 && canScroll) toReading(); // finger down: content up
      touchY = y;
    }, P);
    // Focus after a click on text stays on <body>, so a key never reaches
    // #convo itself: listen on the window and filter by where focus is.
    function pageKey(t) {
      return !!t && (t === convo || /^(BODY|HTML)$/.test(t.tagName || "") || !!(convo.contains && convo.contains(t)));
    }
    if (window.addEventListener) window.addEventListener("keydown", function (e) {
      var k = e && e.key, t = e && e.target;
      if (!pageKey(t) || typing(t) || e.defaultPrevented) return;
      if (k === "ArrowUp" || k === "PageUp" || k === "Home" || (k === " " && e.shiftKey)) {
        if (mode === JUMPING) endJump();
        if (canScroll && shown()) toReading(true);
      }
    }, { passive: true, capture: true });
    convo.addEventListener("pointerdown", function (e) {
      pressed = true;
      if (e && e.target === convo && typeof e.offsetX === "number" && e.offsetX >= convo.clientWidth - 12) {
        onBar = true;
        if (mode === JUMPING) endJump();
        toReading(); // the scrollbar: its drag is the user's, not ours to pin
      }
    }, P);
    // A click on a summary toggles its block; keep that row where it was.
    convo.addEventListener("click", function (e) {
      var s = mode === READING && e && e.target && e.target.closest && e.target.closest("summary");
      if (s) capture(s);
    }, true);
    convo.addEventListener("scroll", onScrollIntent, P);
    convo.addEventListener("scrollend", function () { if (mode === JUMPING) endJumpPhased(); }, P);
    if (window.addEventListener) {
      window.addEventListener("pointerup", release, P);
      window.addEventListener("pointercancel", release, P);
      // A press on a scrollbar may never report its release: a move with no
      // button down, or the window losing focus, is the release.
      window.addEventListener("pointermove", function (e) { if (pressed && e && e.buttons === 0) release(); }, P);
      window.addEventListener("blur", release, P);
    }
    watch(onResize, onRemoved);
    if (window.MutationObserver) {
      // Details can close and reopen within a frame without a final resize.
      new MutationObserver(queuePin).observe(convo, { subtree: true, attributes: true, attributeFilter: ["open"] });
    }
    if (btn) btn.addEventListener("click", follow);
    if (convo.setAttribute) convo.setAttribute("data-scroll", mode);
    return api;
  }
  function convoVisible() { return ConvoScroll.shown(); }
  function atBottom() { return ConvoScroll.atBottom(); }
  function pinned() { return ConvoScroll.following(); }
  function pinConvo() { ConvoScroll.pin(); }
  function queuePinConvo() { ConvoScroll.queuePin(); }
  function followConvo() { ConvoScroll.follow(); }
  function syncConvoBottom() { ConvoScroll.syncBtn(); }
  function queueSyncConvoBottom() { ConvoScroll.queueBtn(); }
