  // --- #convo scroll controller ----------------------------------------------
  // One owner of #convo's scroll position, in three explicit modes:
  //   FOLLOW  pinned to the bottom, re-pinned in a ResizeObserver callback
  //           (after layout, before paint) so growth never shows a cut-off frame;
  //   READING anchored by identity: a visible element plus its offset from the
  //           viewport top, so content that changes above it never moves it;
  //   JUMPING a smooth programmatic scroll: swaps and observers write nothing
  //           until scrollend, an idle fallback, or the user takes over.
  // Upward intent (wheel, touch, key, scrollbar) leaves FOLLOW at once; reaching
  // the bottom re-arms it. Every own write goes through set(), which records the
  // expected offset: the asynchronous scroll event it causes is recognized by
  // value, so no input event can clear it and drop FOLLOW by mistake.
  function createConvoScroll(onFollow) {
    var convo = $("convo"), btn = $("convo-bottom-btn"), hasOwn = Object.prototype.hasOwnProperty;
    var FOLLOW = "follow", READING = "reading", JUMPING = "jumping";
    var NEAR = 2, REARM = 24, EXPECT_MS = 800, ANCHOR_MS = 700, REST_MS = 280, intentAt = 0, restTimer = 0;
    var mode = FOLLOW, anchor = null, anchorUntil = 0, expect = [], lastTop = convo && !(typeof swapBoot !== "undefined" && swapBoot) ? convo.scrollTop : 0, canScroll = true;
    var glide = null, glideFrame = 0;
    var pendingReadTop = null, phasedTop = null, phasedPin = false;
    var pinFrame = 0, compFrame = 0, capFrame = 0, btnFrame = 0, btnShown = false;
    var pressed = false, onBar = false, touchY = null, jumpTimer = 0, jumpEnd = 0, lastMax = 0, lastClient = 0;
    var api = {};
    function now() { return Date.now(); }
    function raf(fn) { return typeof requestAnimationFrame === "function" ? requestAnimationFrame(fn) : (fn(), 0); }
    // The layout phases (wb/layout-phase.js), or now where there are none.
    function readPhase(fn) { wsReadPhase(fn); }
    function writePhase(fn) { wsWritePhase(fn); }
    function shown() { return !!convo && (paneObserver && hasOwn.call(paneVisible, "convo") ? paneVisible.convo : visible(convo)); }
    function maxTop() { return Math.max(0, convo.scrollHeight - convo.clientHeight); }
    // What the last layout looked like: a scroll that follows a change of the
    // bottom or of #convo's own box is the layout's, not the reader's.
    function mark() { lastMax = maxTop(); lastClient = convo.clientHeight; }
    function gap() { return convo.scrollHeight - convo.clientHeight - convo.scrollTop; }
    function edge() { return convo.getBoundingClientRect().top + convo.clientTop; }
    function sized(el) { var r = el.getBoundingClientRect(); return r.height || r.width ? r : null; }
    function live(el) { return !!el && el.isConnected !== false; }
    // A range spacer (dashboard-conversation.js) stands for evicted rows and
    // its top is its first row's: each item { k, s, m, v } is a row's flow
    // height with margins, top margin, and whether it took flex space, so a
    // later key sits below by the shown rows before it plus a gap after each.
    // Split, join and eviction move keys between spacers, so a keyed reference
    // on one is re-found by key and measured at that key, never the node's top.
    function rangeOff(el, key) {
      var R = el.wsRange, y = 0;
      for (var i = 0; i < R.items.length; i++) {
        var it = R.items[i];
        if (it.k === key) return y + (it.m || 0);
        if (it.v) y += it.s + R.gap;
      }
      return NaN;
    }
    function resolve(r) {
      if (r.key && (!live(r.el) || r.el.wsRange)) {
        var box = entriesBox(), keys = box && entryKeys(box);
        r.el = keys && keys[r.key] || null;
      }
      return live(r.el) && sized(r.el) ? r.el : null;
    }
    function topOf(r) { var rc = sized(r.el); return !rc ? NaN : r.el.wsRange ? rc.top + rangeOff(r.el, r.key) : rc.top; }
    function setMode(m) {
      if (m === mode) return;
      if (m !== FOLLOW) cancelGlide();
      mode = m;
      // Reclaim before the caller pins against the resulting content height.
      if (m === FOLLOW && onFollow) onFollow();
      pendingReadTop = null;
      if (convo.setAttribute) convo.setAttribute("data-scroll", m);
    }
    // The only writer. The offset the browser settled on is what its scroll
    // event will report, so that is what is recorded, with a time limit.
    function set(top, why) {
      if (!convo || mode === JUMPING) return false;
      var before = convo.scrollTop;
      convo.scrollTop = top;
      var after = convo.scrollTop;
      if (after === before) return false;
      if (pendingReadTop !== null) pendingReadTop += after - before;
      expect.push({ top: after, at: now() });
      if (expect.length > 8) expect.shift();
      lastTop = after;
      api.last = why;
      return true;
    }
    function own(t) {
      var t0 = now(), hit = false;
      expect = expect.filter(function (e) {
        if (t0 - e.at > EXPECT_MS) return false;
        if (Math.abs(e.top - t) <= 1) hit = true;
        return true;
      });
      if (hit) expect = []; // one event reports every write before it
      return hit;
    }
    // --- FOLLOW ---------------------------------------------------------------
    // Only FOLLOW can ease a live message into view. ResizeObserver and
    // stream pins share this target. User intent immediately owns the offset.
    function cancelGlide() {
      if (glideFrame) cancelAnimationFrame(glideFrame);
      glideFrame = 0;
      glide = null;
    }
    function glideToBottom() {
      if (mode !== FOLLOW || onBar || glide || typeof requestAnimationFrame !== "function") return;
      glide = { start: now(), from: null };
      queuePin();
    }
    function finishGlide() {
      if (!glide) return;
      cancelGlide();
      queuePin();
    }
    function pin() {
      if (mode !== FOLLOW || !shown() || onBar) return;
      mark();
      if (glide) {
        var top = convo.scrollTop, remaining = lastMax - top;
        var t = Math.min(1, (now() - glide.start) / 280);
        if (t < 1 && remaining > NEAR) {
          if (glide.from === null) glide.from = Math.max(top, lastMax - lastClient * .65);
          set(Math.max(top, lastMax - (lastMax - glide.from) * Math.pow(1 - t, 3)), "glide");
          if (!glideFrame) glideFrame = raf(function () { glideFrame = 0; pin(); });
          return;
        }
        cancelGlide();
      }
      set(convo.scrollHeight, "pin");
    }
    function queuePin() {
      if (typeof swapBoot !== "undefined" && swapBoot) { pinPhased(); return; }
      if (mode !== FOLLOW || !convo || pinFrame) return;
      // In the read phase where there is one (its write is a scroll offset).
      pinFrame = -1; wsReadPhase(function () { if (pinFrame === -1) { pinFrame = 0; pin(); } });
    }
    function toFollow() {
      if (mode === FOLLOW) { pin(); return; }
      if (mode === JUMPING) { clearTimeout(jumpTimer); jumpTimer = 0; }
      setMode(FOLLOW); anchor = null; anchorUntil = 0;
      pin(); queueBtn();
    }
    function toReading(tentative) {
      intentAt = now();
      if (mode === READING) {
        if (!tentative && pendingReadTop !== null) { pendingReadTop = null; queueBtn(); }
        queueRest();
        return;
      }
      if (mode === JUMPING) endJump();
      if (mode === READING) return;
      if (pinFrame && typeof cancelAnimationFrame === "function") cancelAnimationFrame(pinFrame);
      pinFrame = 0;
      setMode(READING);
      if (tentative) pendingReadTop = convo.scrollTop;
      queueCapture(); queueBtn(); queueRest();
    }
    // READING never rests on the bottom. Nothing can re-arm FOLLOW there: the
    // browser emits no scroll event at the edge, and the capsule is hidden
    // within NEAR of it. So an intent that did not move the view (a 1px wheel
    // jitter, a key with body focus), or a shrink that clamped the reader onto
    // the bottom, is settled by a timer once input has been quiet for REST_MS:
    // if the reader has moved at most NEAR, it is FOLLOW. A live update can
    // move the bottom away without increasing the distance the reader moved.
    function queueRest() {
      if (restTimer || mode !== READING || typeof setTimeout !== "function") return;
      restTimer = setTimeout(rest, Math.max(0, intentAt + REST_MS - now()) + 60);
    }
    function rest() {
      restTimer = 0;
      if (mode !== READING || !shown() || pressed || onBar) return;
      if (compFrame || now() - intentAt < REST_MS) { queueRest(); return; } // a pending anchor pass runs first
      if (pendingReadTop !== null || gap() <= NEAR) toFollow();
    }
    function settle() {
      if (!shown()) return;
      if (mode === READING && gap() <= NEAR) toFollow();
      else if (mode === FOLLOW) pin();
      else if (pendingReadTop !== null) queueRest();
    }
    // --- READING: identity anchor ---------------------------------------------
    // An element that can hold the reader's place: in the content flow and with
    // a height. A sticky or fixed child (the history header, the zero-height
    // jump-arrow wrap that is always #convo's first child) sits at the pane's
    // top whatever the scroll, and an absolute one (hover actions) hangs over
    // its row, so anchoring on one never moves the view when an older page
    // lands above it; a zero-height or hidden one has no place.
    function placed(el) {
      var r = el.getBoundingClientRect();
      if (!r.height) return null;
      var p = window.getComputedStyle ? window.getComputedStyle(el).position : "";
      return p === "sticky" || p === "fixed" || p === "absolute" ? null : r;
    }
    // First child whose bottom is below y; flow children are monotonic, and an
    // unplaced one (hidden, sticky) is skipped, so this is a binary search.
    function below(kids, y) {
      var lo = 0, hi = kids.length - 1, found = null;
      while (lo <= hi) {
        var mid = (lo + hi) >> 1, k = mid, r = null;
        while (k <= hi && !(r = placed(kids[k]))) k++;
        if (k > hi) { hi = mid - 1; continue; }
        if (r.bottom > y) { found = kids[k]; hi = mid - 1; } else lo = k + 1;
      }
      return found;
    }
    // #r-entries and #r-convlive are display:contents: no box, so the content
    // boxes are their children, and those stand in for them under #convo.
    function region(n) { return n === $("r-entries") || n === $("r-convlive"); }
    function kidsOf(node) {
      if (node !== convo) return node.children;
      var out = [];
      Array.prototype.forEach.call(convo.children, function (c) {
        if (region(c)) Array.prototype.push.apply(out, c.children); else out.push(c);
      });
      return out;
    }
    // The entries box is never the pick, even when its top is in view (the
    // pane at scrollTop 0): an older page lands inside it, so its top never
    // moves, and anchoring on it held nothing while pages chained (261129).
    // With no laid-out row of its own under the edge, nothing is picked.
    function pick(y) {
      var node = convo, hit = null, box = entriesBox();
      for (var depth = 0; depth < 6; depth++) {
        var next = below(kidsOf(node), y);
        if (!next) break;
        hit = next;
        if (next !== box && next.getBoundingClientRect().top >= y) break;
        node = next;
      }
      return hit === box ? null : hit;
    }
    // A box child hidden by attribute (absorbed marker, folded reply, clustered
    // turn) has no box; telling so reads no layout.
    function shut(n) {
      return n.hasAttribute("hidden");
    }
    // The element, its entry row (re-found by key when a merge replaces the
    // node), then its region, deepest first: the first one still laid out wins.
    // Under the entries box the region is the box, which would hold nothing,
    // so the next laid-out rows stand in: an older page can supersede the row
    // itself (a turn summary becomes a hidden absorbed marker, a cluster header
    // is rebuilt) but lands above the rows after it. Whiteboard-only mode hides
    // long runs of rows, so the walk passes them until two keyed rows are found;
    // a laid-out unkeyed row (a cluster header) on the way stands in unkeyed.
    function refs(el, y) {
      var list = [], box = entriesBox(), row = el.closest ? el.closest("[data-entry]") : null, top = el, more = [], keyed = 0;
      while (top.parentNode && top.parentNode !== convo && !region(top.parentNode)) top = top.parentNode;
      if (top === box && el !== box) {
        var unit = el;
        while (unit.parentNode !== box) unit = unit.parentNode;
        for (var s = unit.nextElementSibling, i = 0; s && keyed < 2 && more.length < 4 && i < 2048; s = s.nextElementSibling, i++) {
          if (shut(s) || !sized(s)) continue;
          more.push(s);
          if (s.getAttribute("data-entry")) keyed++;
        }
        top = null;
      }
      [el, row, top].concat(more).forEach(function (n) {
        if (n && n !== convo && !list.some(function (r) { return r.el === n; })) {
          var r = { el: n, key: n === row || more.indexOf(n) >= 0 ? n.getAttribute("data-entry") || "" : "" };
          r.off = n.getBoundingClientRect().top + (n.wsRange ? rangeOff(n, r.key) : 0) - y; list.push(r);
        }
      });
      return list;
    }
    function capture(from) {
      if (!convo || !shown()) return null;
      var y = edge(), el = from || pick(y);
      anchor = el ? { top: convo.scrollTop, refs: refs(el, y) } : null;
      anchorUntil = from ? now() + ANCHOR_MS : 0;
      return anchor;
    }
    function find(a) {
      for (var i = 0; i < a.refs.length; i++) {
        var r = a.refs[i];
        if (resolve(r) && isFinite(r.off) && isFinite(topOf(r))) return r;
      }
      return null;
    }
    function rebase(a, y) {
      a.top = convo.scrollTop;
      a.refs.forEach(function (r) { r.off = resolve(r) ? topOf(r) - y : NaN; });
    }
    // Move scrollTop by how far the anchor drifted from where the user left it
    // (abs: from its recorded offset, for a pane that was hidden and shown).
    function compensate(abs) {
      var a = anchor;
      if (!a || mode !== READING || !shown()) return;
      var r = find(a);
      if (!r) { anchor = null; queueCapture(); return; }
      var y = edge(), st = convo.scrollTop;
      // A shrink clamps scrollTop to the new bottom before this runs; a reader
      // never lands exactly on the bottom by scrolling up, so that drop is the
      // layout's, and the position the reader left is the one that counts.
      var read = !abs && st < lastTop - 0.5 && gap() <= 0.5 ? lastTop : st;
      var d = topOf(r) - y - (abs ? r.off : r.off - (read - a.top));
      if (Math.abs(d) < 1) { lastTop = st; return; }
      set(st + d, "anchor");
      rebase(a, y);
    }
    function queueComp() {
      if (compFrame || mode !== READING) return;
      compFrame = raf(function () { compFrame = 0; compensate(); });
    }
    function queueCapture() {
      if (capFrame) return;
      capFrame = raf(function () {
        capFrame = 0;
        if (mode === READING && now() >= anchorUntil) capture();
      });
    }
    // A swap or merge is about to change the DOM: remember how to put it back.
    function captureAnchor() {
      if (mode === READING && !anchor) capture();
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
      if (mode === JUMPING) { clearTimeout(jumpTimer); jumpTimer = 0; }
      setMode(READING);
      pendingReadTop = null;
      var y = edge();
      anchor = { top: convo.scrollTop, refs: refs(el, y) };
      anchor.refs[0].off = off;
      compensate(true);
      lastTop = convo.scrollTop;
      queueBtn();
      return true;
    }
    // The pane was hidden and shown: its offset was lost, its anchor was not.
    function revealed() {
      if (!shown()) return;
      if (mode === FOLLOW) pin();
      else if (mode === READING && anchor) compensate(true);
      lastTop = convo.scrollTop;
      if (mode === READING && (pendingReadTop !== null || gap() <= NEAR)) queueRest(); // rest() gave up while hidden
      queueBtn();
    }
    // --- JUMPING --------------------------------------------------------------
    function armJump(ms) {
      clearTimeout(jumpTimer);
      jumpTimer = setTimeout(endJump, Math.max(0, Math.min(ms, jumpEnd - now())));
    }
    function endJump() {
      clearTimeout(jumpTimer); jumpTimer = 0;
      if (mode !== JUMPING) return;
      setMode(READING); anchor = null;
      if (shown() && gap() <= NEAR) toFollow(); else { queueCapture(); queueBtn(); }
    }
    // opts is a block string or { block, instant }: instant is a restore (a
    // replayed or deferred session-return jump), which lands now instead of
    // travelling the pane for seconds.
    function jump(target, opts) {
      if (!convo || !target || typeof target.scrollIntoView !== "function") return false;
      var block = typeof opts === "string" ? opts : opts && opts.block;
      var smooth = !(opts && opts.instant) && !(typeof reducedMotion === "function" && reducedMotion());
      setMode(smooth ? JUMPING : READING);
      pendingReadTop = null;
      anchor = null;
      target.scrollIntoView({ block: block || "center", behavior: smooth ? "smooth" : "instant" });
      if (smooth) { jumpEnd = now() + 2500; armJump(500); } else queueCapture();
      queueBtn();
      return true;
    }
    // Sending, or the jump-to-bottom button: follow again, now.
    function follow() {
      if (mode === JUMPING) { clearTimeout(jumpTimer); jumpTimer = 0; }
      setMode(FOLLOW); anchor = null; anchorUntil = 0;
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
    function syncBtn() {
      if (!btn || !convo) return;
      setBtn(btnWanted());
    }
    // Scroll-driven: read in the layout scheduler's read pass and toggle in
    // its write pass, so a scroll never forces a layout of its own.
    function queueBtn() {
      if (!btn || !convo || btnFrame) return;
      btnFrame = -1;
      readPhase(function () {
        if (btnFrame !== -1) return;
        btnFrame = 0;
        if (!btn || !convo) return;
        var show = btnWanted();
        writePhase(function () { if (btn) setBtn(show); });
      });
    }
    // --- events ---------------------------------------------------------------
    function onScroll() {
      if (!shown()) return;
      var t = convo.scrollTop, prev = lastTop, g = gap(), max = maxTop();
      var clamped = max < lastMax && t >= max - NEAR, resized = convo.clientHeight !== lastClient;
      lastTop = t;
      if (mode === JUMPING) { armJump(160); queueBtn(); return; }
      if (own(t)) { queueBtn(); return; }
      if (mode === FOLLOW) {
        // A pending pin means a swap or disclosure changed the layout. The
        // browser can clamp at an intermediate layout, then report the scroll
        // after the content has already grown past that intermediate bottom.
        if (t < prev - 0.5) {
          if (pinFrame || clamped || resized) queuePin();
          else if (g > NEAR) toReading();
        }
      } else if (g <= NEAR && t < prev - 0.5) {
        // Upward onto the bottom is a shrink's clamp, not the reader: keep the
        // position they left and let the anchor put it back.
        lastTop = prev; queueComp(); queueRest();
      } else if (g <= NEAR || (g <= REARM && t > prev)) toFollow();
      else {
        if (pendingReadTop !== null && !clamped && !resized && t < pendingReadTop - NEAR) pendingReadTop = null;
        queueCapture();
      }
      mark();
      queueBtn();
    }
    function onResize() {
      if (shown()) {
        canScroll = convo.scrollHeight > convo.clientHeight;
        mark();
        if (mode === FOLLOW) pin();
        else if (mode === READING) { if (canScroll) { compensate(); if (gap() <= NEAR) queueRest(); } else toFollow(); }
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
        var want = new Set([convo, $("mmwbox"), $("qcbox"), $("apbox")]);
        ids.forEach(function (id) {
          var r = $(id);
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
        ids.forEach(function (id) { var r = $(id); if (r) mo.observe(r, { childList: true }); });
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
      cancelGlide();
      [pinFrame, compFrame, capFrame, btnFrame].forEach(function (f) { if (f && typeof cancelAnimationFrame === "function") cancelAnimationFrame(f); });
      pinFrame = compFrame = capFrame = btnFrame = 0;
      clearTimeout(restTimer); clearTimeout(jumpTimer);
      restTimer = jumpTimer = 0;
      phasedTop = null; phasedPin = false;
      anchor = null; anchorUntil = 0; expect = []; pendingReadTop = null;
      pressed = onBar = false; touchY = null;
      if (!convo) return;
      setMode(FOLLOW);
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
      readPhase(function () {
        phasedPin = false;
        if (mode !== FOLLOW || !shown() || onBar) return;
        mark();
        var before = convo.scrollTop, top = lastMax;
        lastTop = before;
        phasedTop = top;
        writePhase(function () {
          phasedTop = null;
          if (mode !== FOLLOW || Math.abs(top - before) < 1) return;
          convo.scrollTop = top;
          expect.push({ top: top, at: now() });
          if (expect.length > 8) expect.shift();
          lastTop = top;
          api.last = "pin";
        });
      });
    }
    function placePhased(el, off) {
      if (!convo || !el) return false;
      if (mode === JUMPING) { clearTimeout(jumpTimer); jumpTimer = 0; }
      // Mode and its attribute belong to the boot's initial writes, before
      // anyone measures; a queued follow pin then sees READING and yields.
      setMode(READING);
      pendingReadTop = null;
      function fallback() {
        mode = FOLLOW; pendingReadTop = null; anchor = null;
        writePhase(function () { if (mode === FOLLOW && convo.setAttribute) convo.setAttribute("data-scroll", FOLLOW); });
        pinPhased();
      }
      readPhase(function () {
        if (!shown()) { fallback(); return; }
        var y = edge(), before = convo.scrollTop;
        anchor = { top: before, refs: refs(el, y) };
        if (!anchor.refs.length) { fallback(); return; }
        anchor.refs[0].off = off;
        var ref = find(anchor);
        if (!ref) { anchor = null; queueCapture(); return; }
        var delta = topOf(ref) - y - ref.off;
        var top = Math.max(0, Math.min(maxTop(), before + delta));
        // Rebase every fallback reference by the known movement, as place()
        // does after its synchronous write, without measuring again.
        anchor.top = top;
        anchor.refs.forEach(function (r) { r.off = resolve(r) ? topOf(r) - y - (top - before) : NaN; });
        phasedTop = top;
        writePhase(function () {
          phasedTop = null;
          if (mode !== READING) return;
          if (Math.abs(top - before) >= 1) {
            convo.scrollTop = top;
            expect.push({ top: top, at: now() });
            if (expect.length > 8) expect.shift();
            lastTop = top;
            api.last = "anchor";
          }
          queueBtn();
        });
      });
      return true;
    }
    Object.assign(api, {
      glideToBottom: glideToBottom, finishGlide: finishGlide,
      watch: watch, mode: function () { return mode; }, following: function () { return mode === FOLLOW; }, shown: shown,
      atBottom: function () { return gap() <= REARM; }, set: set, pin: pin, queuePin: queuePin, follow: follow, jump: jump,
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
    convo.addEventListener("scroll", onScroll, P);
    convo.addEventListener("scrollend", function () { if (mode === JUMPING) endJump(); }, P);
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
