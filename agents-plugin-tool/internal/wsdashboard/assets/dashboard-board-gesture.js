  // Session-bound outer board owner. Native handlers only record input; geometry
  // and native scroll attribution share the free-canvas frame's sampled top.
  var BOARD_GESTURE_QUIET_MS = 280;
  function createBoardScroll() {
    var col = null, epoch = 0, intent = 0, mode = "IDLE", top = 0, max = Infinity;
    var expected = [], jump = null, timer = 0, frame = 0, pending = false;
    var endPending = false, measured = false;
    var held = {}, lastInput = 0, dirty = false, tasks = {}, depth = 0, handles = new Set();
    var listeners = [], lastPane = true, cancelNative = false, drag = null, dragFrame = 0, contact = null, pinHandle = null;
    var api = {};
    var reading = null, batch = null, generation = 0, queued = false, applying = false, preparing = false, projection = null;
    var readingMO = null, readingCard = null, rebaseReading = false, pendingRestore = null;
    function observeReading() {
      var card = reading && reading.primary.node;
      if (card === readingCard) return;
      if (readingMO) readingMO.disconnect();
      readingCard = card;
      if (!card || typeof MutationObserver !== "function") return;
      if (!readingMO) readingMO = new MutationObserver(current(function () { applyGeometryDelta("render", { layout: true }); }));
      readingMO.observe(card, { subtree: true, childList: true, characterData: true,
        attributes: true, attributeFilter: ["src", "open", "hidden", "id", "data-entry", "data-key", "data-doc-key"] });
    }
    function capture(ref, offset) {
      if (!col || !measured || typeof boardReadingCapture !== "function") return null;
      var pin = !ref && typeof freePinned === "function" ? freePinned() : null;
      top = api.sampledTop = col.scrollTop;
      return boardReadingCapture(col, top, ref || pin && pin.node, offset);
    }
    function remember(ref, offset) {
      if (mode === "IDLE" || api.blocked() || batch || applying) return;
      reading = capture(ref, offset); observeReading();
    }
    function ensureBatch(reason, ref, offset) {
      if (!batch) batch = { session: epoch, intent: intent, generation: ++generation,
        reason: reason, reading: reading || capture(ref, offset), layout: false, structural: /^(board|hydrate|graft|dock|filter|sheet|restore|maximize)/.test(reason || "") };
      if (pendingRestore && pendingRestore.session === epoch && pendingRestore.intent === intent && !batch.restore) { batch.restore = pendingRestore; batch.layout = true; }
      return batch;
    }
    function readBatch(b, synchronous, nativeTop) {
      if (!col || b !== batch || b.session !== epoch || depth || mode === "IDLE" || api.blocked()) return null;
      var saved = b.reading, prepared = false;
      var resolved = typeof boardReadingResolve === "function" ? boardReadingResolve(saved, col) : null;
      if (b.restore) {
        var target = anchorNode(b.restore.key);
        if (target && col.contains(target) && !target.hidden && !target.hasAttribute("data-max")) {
          resolved = { node: target, card: target, fresh: true,
            offset: typeof b.restore.offset === "number" ? b.restore.offset : anchorRailInset(col) };
        }
      }
      var p = { batch: b, intent: intent, generation: b.generation, resolved: resolved, delta: 0, synchronous: synchronous };
      // Hydrate entering slots before the shared geometry probe. Final writes
      // consume their prepared bodies and collapse snapshots without reads.
      if (b.layout && typeof freeComputeWindow === "function" && typeof freeActive !== "undefined") {
        prepared = true;
        var prepList = anchorCards(), prepNode = resolved && resolved.card || anchorCurrent();
        var prepIdx = Math.max(0, anchorCache && anchorCache.indexByNode.has(prepNode) ? anchorCache.indexByNode.get(prepNode) : 0);
        var prepWindow = { start: Math.max(0, prepIdx - FREE_MAX_WINDOW), end: Math.min(prepList.length - 1, prepIdx + FREE_MAX_WINDOW) };
        preparing = true;
        try {
          for (var hi = prepWindow.start; hi <= prepWindow.end; hi++) {
            var hn = prepList[hi]; freeSetOffWindow(hn, null);
            if (hn.hasAttribute("data-wb-virtual")) virtualHydrate(hn, { immediate: hi === prepIdx });
          }
        } finally { preparing = false; }
        for (var mh = prepWindow.start; mh <= prepWindow.end; mh++) {
          var measuredCard = prepList[mh];
          if (boardReadingEligible(measuredCard, col)) freeLaidH.set(measuredCard, freeMeasureHeight(measuredCard));
        }
        var finalWindow = freeComputeWindow(prepList, prepIdx, anchorSized.h);
        p.collapse = new Map(); p.departing = [];
        var departing = new Set(freePos.keys());
        for (var dh = prepWindow.start; dh <= prepWindow.end; dh++) departing.add(prepList[dh]);
        if (b.structural) prepList.forEach(function (n, idx) { if (idx < prepWindow.start || idx > prepWindow.end) departing.add(n); });
        departing.forEach(function (n) {
          var idx = anchorCache && anchorCache.indexByNode.get(n);
          if (idx >= finalWindow.start && idx <= finalWindow.end) return;
          p.departing.push(n);
          var desc = virtualDescribeNode(n);
          if (!desc.collapsed && !virtualIsItemExempt(desc) && n.querySelector(":scope > .tophead")) {
            p.collapse.set(n, virtualCaptureForCollapse(n, false));
          }
        });
      }
      // PREPARE can clamp native bounds again. Reuse RO's sample only when
      // no preparation intervened; keep attribution and its request ledger in
      // sample(), without takeover/flush side effects from this geometry pass.
      var measuredTop = typeof nativeTop === "number" && !prepared ? nativeTop : col.scrollTop;
      top = api.sampledTop = p.top = measuredTop;
      p.scrollportOriginY = BoardViewportDOM.origin(col);
      if (resolved && !resolved.fresh) {
        p.actual = synchronous && typeof freePin !== "undefined" && freePin && resolved.node === freePin.node && typeof freeOffset === "function"
          ? freeOffset(resolved.node, col)
          : resolved.node.getBoundingClientRect().top - p.scrollportOriginY;
        p.y = resolved.y;
        p.delta = p.actual - resolved.offset;
      }
      if (resolved && resolved.fresh) b.layout = true;
      if (b.layout && typeof anchorSized !== "undefined") {
        var board = region("board");
        p.topPad = freeTopPad(board);
        p.boardOffset = board && col ? board.getBoundingClientRect().top - col.getBoundingClientRect().top - (col.clientTop || 0) + measuredTop : 0;
        var more = board && board.querySelector("button.closed-more[data-closed-next]:not([hidden]):not([data-state-filtered])");
        p.moreHeight = more ? more.offsetHeight || 36 : 36;
        BoardViewport.cacheGeometry(p.scrollportOriginY, p.boardOffset);
        var list = anchorCards();
        for (var i = Math.max(0, freeWinStart); i <= Math.min(list.length - 1, freeWinEnd); i++) {
          var card = list[i];
          if (boardReadingEligible(card, col)) freeLaidH.set(card, freeMeasureHeight(card));
        }
      }
      if (b.restore && resolved && typeof b.restore.offset === "number") {
        // First-height frames temporarily expose only the topic header. Keep
        // the original request while publishing a visible interim baseline;
        // the existing frame/RO transaction retries once that height is usable.
        var restoreHeight = freeLaidHeight(resolved.card);
        p.restoreOffset = b.restore.offset;
        if (p.restoreOffset < 0 && -p.restoreOffset >= restoreHeight - 1) p.restoreOffset = -Math.max(0, restoreHeight - 120);
        p.pendingRestore = p.restoreOffset !== b.restore.offset && q(".doc-frame[data-srcdoc]:not(.doc-frame-next)", resolved.card).some(function (f) {
          if (parseFloat(f.style.height) > 0 || f.hidden || f.wbNext || f.wbOut) return false;
          if (!(f.tagName === "DIV" || f.wbFirst)) return false;
          if (typeof frameShown === "function") return frameShown(f);
          for (var parent = f.parentElement; parent && parent !== col; parent = parent.parentElement) {
            if (parent.hidden || parent.getAttribute("data-wb-folded") === "1" || parent.tagName === "DETAILS" && !parent.open) return false;
          }
          return true;
        });
      }
      if (resolved) {
        p.publish = b.restore ? boardReadingCapture(col, measuredTop, null, undefined, resolved.card) : boardReadingCapture(col, measuredTop, resolved.node);
        if (!p.publish || p.publish.primary.key !== anchorId(resolved.card)) {
          p.publish = { primary: { key: anchorId(resolved.card), node: resolved.card, inner: resolved.node,
            offset: resolved.node.getBoundingClientRect().top - p.scrollportOriginY, cardOffset: resolved.card.getBoundingClientRect().top - p.scrollportOriginY,
            relative: 0, refs: [], y: resolved.y }, next: [], previous: [], top: measuredTop, scrollportOriginY: p.scrollportOriginY, boardOriginY: p.boardOffset };
        }
      }
      if (p.publish && resolved && typeof p.y === "number") p.publish = boardMapReading(p.publish, function (ref) { return ref === p.publish.primary ? Object.assign({}, ref, { y: p.y }) : ref; }, measuredTop);
      if (p.publish && resolved && resolved.fresh) p.publish = boardMapReading(p.publish, function (ref) { return ref === p.publish.primary ? Object.assign({}, ref, { y: ref.cardOffset + measuredTop - p.boardOffset }) : ref; }, measuredTop);
      p.max = Math.max(0, col.scrollHeight - col.clientHeight);
      return p;
    }
    function writeBatch(p) {
      if (!p || p.batch !== batch || p.batch.session !== epoch) return;
      if (p.intent !== intent || p.generation !== batch.generation) { scheduleBatch(); return; }
      if (depth || api.blocked() || mode === "IDLE") return;
      var b = batch, r = p.resolved, priorPhased = typeof anchorPhased !== "undefined" && anchorPhased;
      applying = true; projection = p;
      return BoardViewport.withPlan(p, function () {
        try {
          if (b.layout && typeof anchorSettle === "function") {
            anchorPhased = true;
            if (r && freeEnabled(col, anchorCards())) {
              if (r.fresh) { if (typeof freeReleasePin === "function") freeReleasePin(); freeJump = null; }
              anchorMark(r.card, { skipVirtual: true });
              var list = anchorCards(), idx = anchorCache && anchorCache.indexByNode.has(r.card) ? anchorCache.indexByNode.get(r.card) : -1;
              freeLayout({ anchorIdx: idx, anchorY: r.fresh ? (idx === 0 ? p.topPad : FREE_RUNWAY_MID) : p.y,
                forceFull: !!b.structural || !!r.fresh, list: list, collapseSnapshots: p.collapse, preparedDepartures: p.departing });
            } else anchorSettle(null);
          }
          var destination = p.top + (p.shift || 0) + p.delta;
          if (r && typeof freePos !== "undefined" && freeActive) {
            var y = freePos.get(r.card);
            if (b.restore && typeof p.restoreOffset === "number" && typeof y === "number") destination = y + (b.restore.scrollportOffset ? p.boardOffset : 0) - p.restoreOffset;
            else if (r.fresh && typeof y === "number") destination = y + p.boardOffset - r.offset;
            else if (typeof y === "number" && typeof p.y === "number") destination = p.top + p.delta + y - p.y;
          }
          // Shrink only the unused runway. The retained reading point may need
          // trailing viewport space after its last following card was removed.
          if (r && typeof freeActive !== "undefined" && freeActive && destination > freeStageWant - anchorSized.h) {
            freeStageWant = Math.ceil(destination + anchorSized.h);
          }
          var bound = typeof freeActive !== "undefined" && freeActive ? Math.max(0, freeStageWant - anchorSized.h) : p.max;
          set(destination, "geometry", { knownTop: p.top, max: bound });
          if (typeof freeJump !== "undefined" && freeJump && !freeJump.moving) freeJump.top = top;
          // Publish measured references projected through planned positions and
          // the single write. Fallback landings retain this baseline for late work.
          reading = boardProjectReading(p.publish, freePos, top);
          if (b.restore) pendingRestore = p.pendingRestore ? Object.assign({}, b.restore, { session: epoch, intent: intent }) : null;
          if (typeof freeActive !== "undefined" && freeActive && freeStagePending && !api.blocked()) {
            var board = region("board");
            if (board && board.style.minHeight !== freeStageWant + "px") board.style.minHeight = freeStageWant + "px";
            freeStagePending = false; max = Math.max(0, freeStageWant - anchorSized.h);
          }
          if (queued === b) queued = false;
          batch = null; dirty = false;
        } finally { projection = null; applying = false; if (typeof anchorPhased !== "undefined") anchorPhased = priorPhased; }
        observeReading();
      });
    }
    function scheduleBatch() {
      if (depth || !batch || queued === batch || !col || mode === "IDLE" || api.blocked()) return;
      queued = batch;
      var session = epoch, scheduled = batch;
      var read = function () {
        if (queued === scheduled) queued = false;
        if (session !== epoch || scheduled !== batch) return;
        var plan = readBatch(batch, false);
        if (!plan) return;
        if (typeof wsWritePhase === "function") wsWritePhase(function () { writeBatch(plan); });
        else writeBatch(plan);
      };
      if (typeof wsReadPhase === "function") wsReadPhase(read);
      else raf(read);
    }
    function applyGeometryDelta(source, value) {
      if (!col || applying || mode === "IDLE") return;
      var b = ensureBatch(source || "geometry");
      b.layout = b.layout || !!(value && value.layout);
      dirty = true;
      scheduleBatch();
    }
    function syncGeometry(nativeTop) {
      if (depth || !col || mode === "IDLE" || api.blocked()) return;
      var b = ensureBatch("resize"), p = readBatch(b, true, nativeTop);
      writeBatch(p);
    }
    function now() { return Date.now(); }
    function current(fn) {
      var session = epoch;
      return BoardViewport.guard(function () { if (session === epoch) return fn.apply(this, arguments); });
    }
    function listen(el, type, fn, opt) {
      fn = current(fn);
      if (!el || !el.addEventListener) return;
      el.addEventListener(type, fn, opt);
      listeners.push(function () { el.removeEventListener(type, fn, opt); });
    }
    function raf(fn) { return requestAnimationFrame(current(fn)); }
    function schedule() {
      if (typeof freeActive !== "undefined" && freeActive && !freeSuspended && typeof freeOnScroll === "function") freeOnScroll();
      else if (!frame) frame = raf(function () { frame = 0; if (col) sample(col.scrollTop); });
    }
    function arm(ms) {
      if (timer) clearTimeout(timer);
      timer = setTimeout(current(quiet), ms === undefined ? BOARD_GESTURE_QUIET_MS : ms);
    }
    function holding() { return Object.keys(held).length > 0; }
    function flush() {
      scheduleBatch();
      var work = tasks; tasks = {};
      var geometry = dirty; dirty = false;
      if (geometry && !batch && typeof freeIdleRecenter === "function") {
        if (freeIdleTimer) clearTimeout(freeIdleTimer);
        freeIdleTimer = 0;
        freeIdleRecenter();
      }
      Object.keys(work).forEach(function (key) { work[key](); });
    }
    function settle() {
      if (mode !== "GESTURING" || holding()) return;
      if (timer) clearTimeout(timer);
      timer = 0; mode = "READING";
      flush();
      if (batch) syncGeometry();
      else remember();
    }
    function endJump(reason) {
      var previous = jump; jump = null;
      if (previous && previous.onEnd) previous.onEnd(reason);
    }
    function quiet() {
      timer = 0;
      if (mode === "JUMPING") {
        if (jump && now() < jump.until) { arm(jump.until - now()); return; }
        mode = measured ? "READING" : "IDLE"; endJump("cap"); flush(); return;
      }
      // A missed release cannot retain a board forever. Active moves refresh
      // lastInput; two seconds without input releases the stale contact.
      if (holding()) {
        if (now() - lastInput < 2000) { arm(2000 - (now() - lastInput)); return; }
        held = {}; drag = null; contact = null;
      }
      settle();
    }
    function editable(n) {
      return !!(n && (n.isContentEditable || (n.closest && n.closest("input, textarea, select, [contenteditable]"))));
    }
    function inner(n) {
      for (var p = n; p && p !== col && p !== doc.body; p = p.parentElement) {
        if (p.wbScrollOwner || (p.classList && (p.classList.contains("bc-body") || p.classList.contains("gal-pbody")))) return true;
        // Inner topic scrollers advertise ownership through viewKit. No layout
        // probes belong in an input listener.
      }
      return false;
    }
    function eligible(e) {
      if (!col || !measured || mode === "IDLE") return false;
      if (!e) return true;
      if (e.defaultPrevented || inner(e.target)) return false;
      if (e.type === "wheel") return !e.ctrlKey && Math.abs(e.deltaY || 0) > Math.abs(e.deltaX || 0);
      if (e.type === "keydown") {
        if (!/^(ArrowUp|ArrowDown|PageUp|PageDown|Home|End| |Spacebar)$/.test(e.key) || editable(e.target)) return false;
        var focus = doc.activeElement;
        if (focus && focus !== doc.body && focus !== doc.documentElement && !col.contains(focus)) return false;
        return col.contains(e.target) || lastPane;
      }
      return true;
    }
    function takeover() {
      if (mode !== "GESTURING" && !batch) rebaseReading = true;
      pendingRestore = null; if (batch) batch.restore = null;
      intent++; mode = "GESTURING"; endJump("user");
      if (pinHandle) pinHandle.end();
      if (typeof anchorCancelNavigation === "function") anchorCancelNavigation();
    }
    function input(e) {
      if (!eligible(e)) return false;
      lastPane = true; lastInput = now();
      if (e && e.type === "pointerdown") held.pointer = e.pointerId === undefined ? true : e.pointerId;
      if (e && e.type === "touchstart") held.touch = true;
      if (e && e.type === "keydown") held.key = e.key;
      if (mode === "JUMPING") { cancelNative = true; pending = true; schedule(); }
      takeover(); arm(); return true;
    }
    function release(e) {
      if (e && e.type === "keyup") {
        if (held.key !== e.key) return;
        delete held.key;
      } else if (e && /^touch/.test(e.type)) {
        if (e.touches && e.touches.length) return;
        delete held.touch;
      } else {
        if (e && e.pointerId !== undefined && contact !== null && e.pointerId !== (Object.prototype.hasOwnProperty.call(held, "pointer") ? held.pointer : contact)) return;
        delete held.pointer; drag = null; contact = null;
      }
      if (mode === "GESTURING") { lastInput = now(); arm(); }
    }
    function own(t) {
      var at = now(), hit = -1;
      expected = expected.filter(function (r) { return at - r.at <= 800 && r.session === epoch; });
      for (var i = 0; i < expected.length; i++) {
        var r = expected[i];
        if (Math.abs(r.top - t) <= 1 || (r.intent === intent && Math.abs(Math.max(0, Math.min(max, r.top)) - t) <= 1)) hit = i;
      }
      if (hit < 0) return false;
      expected.splice(0, hit + 1); return true;
    }
    function sample(t, bound) {
      if (!col) return;
      if (typeof bound === "number" && bound >= 0) max = bound;
      var moved = Math.abs(t - top) > 0.5;
      var attributed = pending && own(t);
      // A stale projected runway can be clamped by the browser. Reconcile in
      // this read phase only, never by reading back from the final writer.
      if (pending && !jump && !attributed && expected.some(function (r) { return r.intent === intent && r.session === epoch; })) {
        max = Math.max(0, col.scrollHeight - col.clientHeight);
        attributed = own(t);
      }
      pending = false;
      if (moved && !attributed && !jump) {
        var prior = reading;
        reading = boardProjectReading(reading, new Map(), t);
        if (batch && batch.reading) batch.reading = batch.reading === prior ? reading : boardProjectReading(batch.reading, new Map(), t);
      }
      top = t;
      if (cancelNative) { cancelNative = false; set(t, "cancel", { force: true, knownTop: t }); attributed = true; }
      if (jump && now() > jump.until) {
        mode = measured ? "READING" : "IDLE"; endJump("cap");
        if (timer) clearTimeout(timer);
        timer = 0; attributed = true; flush();
      }
      if (jump && jump.intent === intent) {
        if (Math.abs(t - jump.top) <= 0.5 && (!jump.waitEnd || endPending)) {
          mode = !measured ? "IDLE" : jump.pin ? "PINNED" : "READING"; endJump("landed");
          if (timer) clearTimeout(timer);
          timer = 0; flush();
        } else if (t >= jump.low - 1 && t <= jump.high + 1) attributed = true;
        else { takeover(); arm(); }
      } else if (mode !== "IDLE" && moved && !attributed) {
        takeover(); lastInput = now(); arm();
      }
      api.sampledTop = top;
      if (endPending) { endPending = false; settle(); }
    }
    function set(t, why, opt) {
      opt = opt || {};
      if (!col || !isFinite(t)) return false;
      if (typeof opt.max === "number") max = Math.max(0, opt.max);
      var before = typeof opt.knownTop === "number" ? opt.knownTop : top;
      t = Math.max(0, Math.min(max, t));
      var automatic = /^(runway-shift|landing-recheck|geometry|history)$/.test(why);
      if (automatic && (mode === "GESTURING" || mode === "JUMPING" || mode === "IDLE")) { dirty = true; return false; }
      if (opt.drag && (!drag || !Object.prototype.hasOwnProperty.call(held, "pointer") || drag.epoch !== intent)) return false;
      // Native scroll rounding can leave exactly half a pixel of residual drift.
      // Suppress it so a late RO cannot repeat the frame correction.
      if (Math.abs(t - before) <= 0.5 && !opt.force) return false;
      expected.push({ top: t, at: now(), why: why, session: epoch, intent: intent });
      if (expected.length > 8) expected.shift();
      api.last = why;
      BoardViewportDOM.scroll(col, t, opt.behavior, opt.force);
      if (opt.behavior !== "smooth") top = t;
      api.sampledTop = top;
      return true;
    }
    function navigate(t, opt) {
      opt = opt || {};
      if (!col || !isFinite(t)) return false;
      // Intent/read phase: generic navigation may follow non-free content growth.
      // The final writer only receives this measured (or caller-projected) bound.
      max = Math.max(0, typeof opt.max === "number" ? opt.max : col.scrollHeight - col.clientHeight);
      t = Math.max(0, Math.min(max, t));
      var replacing = !!jump;
      endJump("replaced");
      if (!opt.freeLanding && typeof freeReleasePin === "function") {
        freeReleasePin(); freeJump = null;
      }
      if (!opt.anchorAlign && typeof anchorProg !== "undefined") anchorProg = null;
      if (replacing) opt = Object.assign({}, opt, { force: true });
      pendingRestore = null; if (batch) batch.restore = null;
      intent++; held = {}; drag = null;
      reading = opt.reading || null; if (batch) { batch.reading = reading; batch.intent = intent; batch.generation = ++generation; }
      if (pinHandle) pinHandle.end();
      if (timer) clearTimeout(timer);
      timer = 0; mode = "READING";
      var from = typeof opt.knownTop === "number" ? opt.knownTop : top;
      var smooth = opt.behavior === "smooth";
      set(t, "jump", opt);
      if (smooth && Math.abs(from - t) > 1) {
        mode = "JUMPING";
        jump = { top: Math.max(0, Math.min(max, t)), low: Math.min(from, t), high: Math.max(from, t), intent: intent, until: now() + 2000, pin: opt.pin !== false, waitEnd: !!opt.freeLanding, onEnd: opt.onEnd };
        arm(2000);
      } else { mode = !measured ? "IDLE" : opt.pin === false ? "READING" : "PINNED"; flush(); if (opt.onEnd) opt.onEnd("landed"); }
      return true;
    }
    function scrollEnd(e) {
      if (e && e.target !== col) return;
      // Settlement happens in a frame: scrollend itself cannot read geometry.
      if ((mode === "GESTURING" && !holding()) || mode === "JUMPING") { endPending = true; schedule(); }
    }
    function dispose() {
      endJump("reset");
      if (pinHandle) pinHandle.end();
      epoch++; intent++;
      listeners.splice(0).forEach(function (off) { off(); });
      if (timer) clearTimeout(timer);
      if (frame) cancelAnimationFrame(frame);
      if (dragFrame) cancelAnimationFrame(dragFrame);
      if (readingMO) readingMO.disconnect();
      readingMO = readingCard = reading = batch = projection = pendingRestore = null; queued = applying = false;
      generation++;
      handles.clear(); depth = 0; timer = frame = dragFrame = 0;
      col = null; contact = null; top = 0; max = Infinity; mode = "IDLE"; held = {}; expected = [];
      tasks = {}; dirty = pending = cancelNative = endPending = measured = false; jump = drag = null;
    }
    function bind(node) {
      if (node === col) return api;
      dispose();
      if (!node || !node.addEventListener) return api;
      col = node; mode = "IDLE"; lastPane = true; measured = false;
      col.wbScrollOwner = true;
      col.style.overflowAnchor = "none";
      if (col.wbViewOwner && col.wbViewOwner.adopt) col.wbViewOwner.adopt();
      ["wheel", "touchstart", "touchmove", "pointerdown"].forEach(function (type) { listen(col, type, input, { passive: true }); });
      listen(window, "pointermove", function (e) {
        if (!Object.prototype.hasOwnProperty.call(held, "pointer")) return;
        if (e.buttons === 0) release(e); else { lastInput = now(); arm(); }
      }, { passive: true });
      listen(col, "scroll", function () { pending = true; schedule(); }, { passive: true });
      listen(col, "scrollend", scrollEnd, { passive: true });
      listen(col, "load", function () { applyGeometryDelta("load", { layout: true }); }, true);
      listen(window, "keydown", input, true);
      ["pointerup", "pointercancel", "lostpointercapture", "touchend", "touchcancel", "keyup"].forEach(function (type) { listen(window, type, release, true); });
      listen(window, "pointerdown", function (e) {
        if (!Object.prototype.hasOwnProperty.call(held, "pointer")) contact = e.pointerId === undefined ? true : e.pointerId;
        if (!col.contains(e.target)) lastPane = false;
      }, true);
      listen(window, "blur", function () { held = {}; drag = null; contact = null; if (mode === "GESTURING") arm(); });
      return api;
    }
    function beginUpdate(reason, ref, offset) {
      if (!applying && col && measured && mode !== "IDLE" && typeof boardReadingCapture === "function") {
        if (!batch && !reading && !dirty && !api.blocked()) reading = capture(ref, offset);
        ensureBatch(reason, ref, offset);
      }
      var h = { session: epoch, intent: intent, reason: reason, done: false, depth: depth + 1 };
      handles.add(h); depth++; return h;
    }
    function commitUpdate(h) {
      if (!handles.has(h) || h.done || h.session !== epoch) return;
      h.done = true; handles.delete(h); depth--;
      if (!depth) scheduleBatch();
    }
    function keep(node, opt, inspect, ref, offset) {
      if (opt.capture === false) return inspect;
      if (typeof boardReadingCapture !== "function") {
        var session = epoch, used = false, legacyHandle = beginUpdate("history");
        inspect.apply = function () {
          if (used) return;
          used = true; commitUpdate(legacyHandle);
          if (session !== epoch || !ref || ref.isConnected === false || !api.ready()) return;
          var delta = ref.getBoundingClientRect().top - offset;
          set(top + delta, "history", { knownTop: top });
        };
        inspect.end = function () { used = true; commitUpdate(legacyHandle); };
        return inspect;
      }
      var h = beginUpdate("history", ref, offset);
      inspect.apply = function () { commitUpdate(h); };
      inspect.end = function () { commitUpdate(h); };
      return inspect;
    }
    function restoreNode(el, offset, scrollportOffset) {
      if (!col || !el || el.isConnected === false || !col.contains(el)) return false;
      if (typeof boardReadingResolve !== "function") {
        var anchor = window.WsBoardAnchor;
        if (!anchor || !anchor.settle) return false;
        anchor.settle();
        var info = anchor.windowInfo && anchor.windowInfo(), y = info && info.posOf(el);
        if (typeof y !== "number" || typeof offset !== "number") return false;
        set(y - offset, "geometry", { knownTop: top }); return true;
      }
      var key = typeof anchorId === "function" ? anchorId(el) : null;
      if (!key || anchorNode(key) !== el || el.hidden || el.hasAttribute("data-max") || typeof freeActive === "undefined" || !freeActive) return false;
      if (typeof offset === "number" && !isFinite(offset)) return false;
      var h = beginUpdate("restore");
      try {
        var b = ensureBatch("restore");
        b.layout = true;
        b.restore = { key: key, offset: offset, scrollportOffset: !!scrollportOffset };
        return true;
      } finally { commitUpdate(h); }
    }
    function pin(ref) {
      if (!col || !ref || !api.ready()) return { apply: function () {}, end: function () {} };
      if (pinHandle) pinHandle.end();
      var a = window.WsBoardAnchor, session = epoch, targetPin = null;
      if (a && a.free && a.free() && a.land) {
        a.land(ref);
        targetPin = typeof freePin !== "undefined" ? freePin : null;
      }
      var offset = ref.getBoundingClientRect().top, ro = null, cap = 0, done = false;
      var h = {
        apply: function () {
          if (done || session !== epoch || !ref.isConnected) return;
          if (targetPin) { if (typeof freePinSync === "function") freePinSync(); return; }
          var delta = ref.getBoundingClientRect().top - offset;
          if (Math.abs(delta) >= 0.5) set(col.scrollTop + delta, "geometry", { knownTop: col.scrollTop, max: col.scrollHeight - col.clientHeight });
        },
        end: function () {
          if (done) return;
          done = true;
          if (ro) ro.disconnect();
          if (cap) clearTimeout(cap);
          if (pinHandle === h) pinHandle = null;
          if (targetPin && typeof freePin !== "undefined" && freePin === targetPin && a.disposePin) a.disposePin();
        }
      };
      pinHandle = h;
      if (!targetPin && typeof ResizeObserver === "function") {
        ro = new ResizeObserver(h.apply);
        Array.prototype.forEach.call(col.children, function (n) { ro.observe(n); });
        if (ref.parentElement && ref.parentElement !== col) ro.observe(ref.parentElement);
        ro.observe(ref);
      }
      cap = setTimeout(h.end, 1500);
      return h;
    }
    api.measure = function (t, bound) { top = api.sampledTop = t; max = Math.max(0, bound); measured = true; BoardViewport.measured(); if (mode === "IDLE") mode = "READING"; };
    api.bounds = function (bound) { max = Math.max(0, bound); };
    api.suspend = function () {
      BoardViewport.suspend();
      if (readingMO) readingMO.disconnect();
      readingCard = null; batch = null; queued = false; generation++;
      handles.clear(); depth = 0;
      mode = "IDLE"; held = {}; drag = null; contact = null; endJump("hidden"); if (timer) clearTimeout(timer); timer = 0; };
    api.bind = bind; api.dispose = dispose; api.owns = function (n) { return !!col && n === col; };
    api.set = set; api.jump = navigate; api.sample = sample; api.input = input; api.release = release;
    api.active = function () { return mode === "GESTURING"; };
    api.blocked = function () { return mode === "GESTURING" || mode === "JUMPING"; };
    api.hold = function (key, fn) { if (!api.blocked()) return false; if (key === "idle" || key === "geometry") dirty = true; else tasks[key] = fn; return true; };
    api.ready = function () { return measured && (mode === "READING" || mode === "PINNED"); };
    api.state = function () { return mode === "PINNED" && typeof freePin !== "undefined" && !freePin ? "READING" : mode; };
    api.keeping = function () { return depth ? api : null; };
    api.beginUpdate = beginUpdate; api.commitUpdate = commitUpdate; api.keep = keep; api.pin = pin; api.restoreNode = restoreNode;
    api.applyGeometryDelta = applyGeometryDelta;
    api.syncGeometry = syncGeometry;
    api.remember = remember;
    api.beforeLayout = function () {
      if (!rebaseReading || batch || !reading) return;
      var saved = capture();
      if (saved) reading = saved;
      rebaseReading = false; api.beforeResize();
    };
    api.beforeResize = function () {
      // The coordinate cache is the pre-delivery snapshot. An admitted layout
      // can update it before its styles become observable (including RO).
      if (!reading || batch) return;
      var p = reading.primary, y = freePos.get(p.node);
      var styled = parseFloat(p.node.style.top);
      if (typeof y === "number" && isFinite(styled) && Math.abs(y - styled) > 0.5) {
        reading = boardMapReading(reading, function (r) {
          return r === p ? boardShiftReference(r, y - styled, y) : r;
        }, reading.top);
      }
    };
    api.hasReading = function () { return !!reading || !!(batch && batch.reading); };
    api.publishReading = function (saved) { if (!batch) { reading = boardFreezeReading(saved); observeReading(); } };
    api.transaction = function () { return !!batch || applying; };
    api.applying = function () { return applying || preparing; };
    api.projectShift = function (delta) { if (!projection) return !!batch; projection.shift = (projection.shift || 0) + delta; return true; };
    api.layout = function () {
      if (applying || !batch || (typeof swapBoot !== "undefined" && swapBoot)) return false;
      batch.layout = true; batch.structural = true; scheduleBatch(); return !api.blocked();
    };
    api.drag = function (owner, delta) {
      if (!col || !owner || !owner.on || !owner.edge || owner.scr !== col || !measured) return false;
      if (!Object.prototype.hasOwnProperty.call(held, "pointer")) {
        if (contact === null || owner.id !== contact || !owner.on || !owner.edge || owner.scr !== col) return false;
        held.pointer = contact; takeover();
      }
      if (mode !== "GESTURING" || dragFrame) return false;
      lastInput = now(); arm();
      drag = { owner: owner, epoch: intent };
      dragFrame = raf(function () { dragFrame = 0; });
      return set(col.scrollTop + delta, "jump", { drag: true, knownTop: col.scrollTop, max: col.scrollHeight - col.clientHeight });
    };
    api.adoptCancel = function () { cancelNative = true; pending = true; schedule(); };
    return api;
  }
  var BoardScroll = BoardViewport.scroll(createBoardScroll());
  window.WsBoardScroll = BoardScroll;
  function boardGestureActive() { return BoardScroll.active(); }
  function boardGestureHold(key, fn) { return BoardScroll.hold(key, fn); }
  function boardGestureInit(col) { return BoardScroll.bind(col); }
  function boardGestureDispose() { BoardScroll.dispose(); }
