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
