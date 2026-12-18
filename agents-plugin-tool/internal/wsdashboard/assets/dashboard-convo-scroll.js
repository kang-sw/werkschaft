  // --- #convo scroll controller ----------------------------------------------
  // One owner of #convo's scroll position, in three explicit modes:
  //   FOLLOW  pinned to the bottom, re-pinned in a ResizeObserver callback
  //           (after layout, before paint) so growth never shows a cut-off frame;
  //   READING anchored by identity: a visible element plus its offset from the
  //           viewport top, so content that changes above it never moves it;
  //   JUMPING a smooth programmatic scroll: swaps and observers write nothing
  //           until scrollend, an idle fallback, or the user takes over.
  // Upward intent (wheel, touch, key, scrollbar) leaves FOLLOW at once; reaching
  // the bottom re-arms it. Every own write records the expected offset: the
  // asynchronous scroll event it causes is recognized by value, so no input
  // event can clear it and drop FOLLOW by mistake.
  //
  // Passive scroll events only record intent: the read pass takes one geometry
  // snapshot and plans a clamped target, the write pass writes the offset
  // (scrollOnly, before DOM/style writes) and separate mode/capsule writes.
  function createConvoScroll(onFollow) {
    var convo = $("convo"), btn = $("convo-bottom-btn"), hasOwn = Object.prototype.hasOwnProperty;
    var FOLLOW = "follow", READING = "reading", JUMPING = "jumping";
    var NEAR = 2, REARM = 24, EXPECT_MS = 800, ANCHOR_MS = 700, REST_MS = 280, intentAt = 0, restTimer = 0;
    var mode = FOLLOW, anchor = null, anchorUntil = 0, expect = [], lastTop = convo && !(typeof swapBoot !== "undefined" && swapBoot) ? convo.scrollTop : 0, canScroll = true;
    var glide = null, glideSeq = 0, glidePendingSeq = null;
    var pendingReadTop = null, phasedTop = null, phasedPin = false;
    var jumpGen = 0, jumpArm = 0;
    var pinFrame = 0, pinClearPending = false, compFrame = 0, capFrame = 0, btnFrame = 0, btnShown = false;
    var pressed = false, onBar = false, touchY = null, jumpTimer = 0, jumpEnd = 0, lastMax = 0, lastClient = 0;
    var epoch = 0, modeWriteHandle = null, modeFollowPending = false;
    var jobOwner = {}, api = {};
    // Local page globals captured so read callbacks never call a free helper.
    function depsOf() {
      return { $: $, entriesBox: entriesBox, entryKeys: entryKeys };
    }
    var deps = depsOf();
    function now() { return Date.now(); }
    function snap() {
      var sh = convo ? convo.scrollHeight : 0, ch = convo ? convo.clientHeight : 0, top = convo ? convo.scrollTop : 0;
      return { top: top, sh: sh, ch: ch, max: Math.max(0, sh - ch), gap: sh - ch - top };
    }
    function shown() { return !!convo && (paneObserver && hasOwn.call(paneVisible, "convo") ? paneVisible.convo : visible(convo)); }
    function maxTop() { return Math.max(0, convo.scrollHeight - convo.clientHeight); }
    // What the last layout looked like: a scroll that follows a change of the
    // bottom or of #convo's own box is the layout's, not the reader's.
    function markFrom(s) { lastMax = s.max; lastClient = s.ch; }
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
        var box = deps.entriesBox(), keys = box && deps.entryKeys(box);
        r.el = keys && keys[r.key] || null;
      }
      return live(r.el) && sized(r.el) ? r.el : null;
    }
    function topOf(r) { var rc = sized(r.el); return !rc ? NaN : r.el.wsRange ? rc.top + rangeOff(r.el, r.key) : rc.top; }
    function setModeNow(m) {
      if (m === mode) return;
      if (m !== FOLLOW) cancelGlide();
      if (modeWriteHandle) { modeWriteHandle.cancel(); modeWriteHandle = null; }
      modeFollowPending = false;
      mode = m;
      // Reclaim before the caller pins against the resulting content height.
      if (m === FOLLOW && onFollow) onFollow();
      pendingReadTop = null;
      if (convo && convo.setAttribute) convo.setAttribute("data-scroll", m);
    }
    // A read-phase mode change updates state at once and writes its attribute
    // and onFollow side effect in a separate ordinary write job.
    function stateMode(m) {
      if (m === mode) return;
      if (m !== FOLLOW) cancelGlide();
      mode = m;
      if (m === FOLLOW) modeFollowPending = true;
      pendingReadTop = null;
      queueModeWrite();
    }
    function queueModeWrite() {
      if (modeWriteHandle) return;
      var ep = epoch;
      modeWriteHandle = wsWritePhase(function () {
        if (ep !== epoch) return;
        modeWriteHandle = null;
        var m = mode, follow = m === FOLLOW && modeFollowPending;
        modeFollowPending = false;
        if (follow && onFollow) {
          onFollow();
          if (m === mode && ep === epoch) queuePin();
        }
        if (convo && convo.setAttribute) convo.setAttribute("data-scroll", m);
      }, { owner: jobOwner, key: "mode" });
    }
    // Planned scroll write. The target is clamped from the read snapshot, so
    // the write never reads scrollTop or scrollHeight after mutating the DOM.
    function makePlan(s, target, why, keepSame) {
      if (!convo || mode === JUMPING) return null;
      var before = s.top, after = Math.max(0, Math.min(s.max, target));
      if (after === before && !keepSame) return null;
      return { ep: epoch, before: before, after: after, why: why, mode: mode };
    }
    function applyPlan(plan) {
      if (!plan || plan.ep !== epoch || !convo) return false;
      if (plan.mode !== mode || mode === JUMPING) return false;
      if (plan.glideSeq !== undefined && plan.glideSeq !== glideSeq) return false;
      var before = plan.before, after = plan.after;
      var nextGlide = plan.nextGlide !== undefined && plan.nextGlide === glideSeq && mode === FOLLOW && plan.ep === epoch;
      if (after === before) { if (nextGlide) queueGlide(); return false; }
      convo.scrollTop = after;
      if (pendingReadTop !== null) pendingReadTop += after - before;
      expect.push({ top: after, at: now() });
      if (expect.length > 8) expect.shift();
      lastTop = after;
      api.last = plan.why;
      if (plan.rebase) {
        var a = plan.rebase.anchor;
        if (a) {
          a.top = after;
          plan.rebase.offs.forEach(function (p) { p[0].off = p[1]; });
        }
        // A read pass can publish a fresh anchor before this offset write;
        // rebase it by the same known scroll delta without measuring in write.
        if (anchor && anchor !== a) {
          var moved = after - before;
          anchor.top = after;
          anchor.refs.forEach(function (r) { r.off -= moved; });
        }
      }
      if (nextGlide) queueGlide();
      return true;
    }
    function queueScroll(plan) {
      if (!plan) return;
      if (plan.clearPin) pinClearPending = true;
      wsWritePhase(function () {
        if (pinClearPending) { pinClearPending = false; pinFrame = 0; }
        applyPlan(plan);
      }, { owner: jobOwner, key: "offset", scrollOnly: true });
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
      glideSeq++;
      glidePendingSeq = null;
      glide = null;
    }
    function glideToBottom() {
      if (mode !== FOLLOW || onBar || glide) return;
      glide = { start: now(), from: null };
      queuePin();
    }
    function finishGlide() {
      if (!glide) return;
      cancelGlide();
      queuePin();
    }
    function queueGlide() {
      if (glidePendingSeq === glideSeq) return;
      var ep = epoch, seq = glideSeq;
      glidePendingSeq = seq;
      wsReadPhase(function () {
        if (ep !== epoch) return;
        if (glidePendingSeq === seq) glidePendingSeq = null;
        if (seq !== glideSeq) return;
        var p = planPin(snap());
        if (p) queueScroll(p);
      }, { owner: jobOwner, key: "glide" });
    }
    function planPin(s) {
      if (mode !== FOLLOW || !shown() || onBar) return null;
      markFrom(s);
      if (glide) {
        var top = s.top, remaining = s.max - top;
        var t = Math.min(1, (now() - glide.start) / 280);
        if (t < 1 && remaining > NEAR) {
          if (glide.from === null) glide.from = Math.max(top, s.max - s.ch * .65);
          var target = Math.max(top, s.max - (s.max - glide.from) * Math.pow(1 - t, 3));
          var p = makePlan(s, target, "glide", true);
          p.glideSeq = glideSeq; p.nextGlide = glideSeq;
          return p;
        }
        cancelGlide();
      }
      return makePlan(s, s.max, "pin");
    }
    function pin() {
      if (!convo || mode !== FOLLOW || onBar) return false;
      var p = planPin(snap());
      if (p) return applyPlan(p);
      return false;
    }
    function queuePin() {
      if (typeof swapBoot !== "undefined" && swapBoot) { pinPhased(); return; }
      if (mode !== FOLLOW || !convo || pinFrame || phasedPin) return;
      // In the read phase where there is one (its write is a scroll offset).
      pinFrame = -1;
      var ep = epoch;
      wsReadPhase(function () {
        if (ep !== epoch || pinFrame !== -1) return;
        var p = planPin(snap());
        if (p) { p.clearPin = true; pinFrame = 1; queueScroll(p); }
        else pinFrame = 0;
      }, { owner: jobOwner, key: "pin" });
    }
    function toFollowPhased(s) {
      if (mode === FOLLOW) {
        var same = planPin(s);
        if (same) queueScroll(same);
        return;
      }
      if (mode === JUMPING) { globalThis.clearTimeout(jumpTimer); jumpTimer = 0; }
      stateMode(FOLLOW); anchor = null; anchorUntil = 0;
      var p = planPin(s);
      if (p) queueScroll(p);
      queueBtnFor(s);
    }
    function toFollow() {
      if (mode === FOLLOW) { pin(); return; }
      if (mode === JUMPING) { globalThis.clearTimeout(jumpTimer); jumpTimer = 0; }
      setModeNow(FOLLOW); anchor = null; anchorUntil = 0;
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
      if (pinFrame) pinFrame = 0;
      setModeNow(READING);
      if (tentative) pendingReadTop = convo ? convo.scrollTop : null;
      queueCapture(); queueBtn(); queueRest();
    }
    function toReadingPhased(tentative, s) {
      intentAt = now();
      if (mode === READING) {
        if (!tentative && pendingReadTop !== null) { pendingReadTop = null; queueBtn(); }
        queueRest();
        return;
      }
      if (mode === JUMPING) {
        globalThis.clearTimeout(jumpTimer); jumpTimer = 0;
        stateMode(READING); anchor = null;
        if (shown() && s.gap <= NEAR) toFollowPhased(s);
        else { queueCapture(); queueBtnFor(s); }
        return;
      }
      if (pinFrame) pinFrame = 0;
      stateMode(READING);
      if (tentative) pendingReadTop = s.top;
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
      if (restTimer || mode !== READING || typeof globalThis.setTimeout !== "function") return;
      restTimer = globalThis.setTimeout(rest, Math.max(0, intentAt + REST_MS - now()) + 60);
    }
    function rest() {
      restTimer = 0;
      if (mode !== READING || !shown() || pressed || onBar) return;
      if (compFrame || now() - intentAt < REST_MS) { queueRest(); return; } // a pending anchor pass runs first
      var s = snap();
      if (pendingReadTop !== null || s.gap <= NEAR) toFollow();
    }
    function settle() {
      if (!shown()) return;
      var s = snap();
      if (mode === READING && s.gap <= NEAR) toFollow();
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
    function region(n) { return n === deps.$("r-entries") || n === deps.$("r-convlive"); }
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
      var node = convo, hit = null, box = deps.entriesBox();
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
      var list = [], box = deps.entriesBox(), row = el.closest ? el.closest("[data-entry]") : null, top = el, more = [], keyed = 0;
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
    function captureWith(from, s) {
      if (!convo || !shown()) return null;
      var y = edge(), el = from || pick(y);
      anchor = el ? { top: s.top, refs: refs(el, y) } : null;
      anchorUntil = from ? now() + ANCHOR_MS : 0;
      return anchor;
    }
    function capture(from) {
      return convo ? captureWith(from, snap()) : null;
    }
    function find(a) {
      for (var i = 0; i < a.refs.length; i++) {
        var r = a.refs[i];
        if (resolve(r) && isFinite(r.off) && isFinite(topOf(r))) return r;
      }
      return null;
    }
    function rebaseOffs(a, y, after, before) {
      return a.refs.map(function (r) {
        return [r, resolve(r) ? topOf(r) - y - (after - before) : NaN];
      });
    }
    // Move scrollTop by how far the anchor drifted from where the user left it
    // (abs: from its recorded offset, for a pane that was hidden and shown).
    function compensatePlan(abs, s) {
      var a = anchor;
      if (!a || mode !== READING || !shown()) return null;
      var r = find(a);
      if (!r) { anchor = null; queueCapture(); return null; }
      var y = edge(), st = s.top;
      // A shrink clamps scrollTop to the new bottom before this runs; a reader
      // never lands exactly on the bottom by scrolling up, so that drop is the
      // layout's, and the position the reader left is the one that counts.
      var read = !abs && st < lastTop - 0.5 && s.gap <= 0.5 ? lastTop : st;
      var d = topOf(r) - y - (abs ? r.off : r.off - (read - a.top));
      if (Math.abs(d) < 1) { lastTop = st; return null; }
      var after = Math.max(0, Math.min(s.max, st + d));
      var offs = rebaseOffs(a, y, after, st);
      if (after === st) {
        a.top = after;
        offs.forEach(function (p) { p[0].off = p[1]; });
        return null;
      }
      var plan = { ep: epoch, before: st, after: after, why: "anchor", mode: mode };
      plan.rebase = { anchor: a, offs: offs };
      return plan;
    }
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
        if (mode === READING && now() >= anchorUntil) captureWith(null, snap());
      }, { owner: jobOwner, key: "capture" });
    }
    // A swap or merge is about to change the DOM: remember how to put it back.
    function captureAnchor() {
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
