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
    function now() { return Date.now(); }
    function listen(el, type, fn, opt) {
      if (!el || !el.addEventListener) return;
      el.addEventListener(type, fn, opt);
      listeners.push(function () { el.removeEventListener(type, fn, opt); });
    }
    function raf(fn) { return requestAnimationFrame(fn); }
    function schedule() {
      if (typeof freeActive !== "undefined" && freeActive && !freeSuspended && typeof freeOnScroll === "function") freeOnScroll();
      else if (!frame) frame = raf(function () { frame = 0; if (col) sample(col.scrollTop); });
    }
    function arm(ms) {
      if (timer) clearTimeout(timer);
      timer = setTimeout(quiet, ms === undefined ? BOARD_GESTURE_QUIET_MS : ms);
    }
    function holding() { return Object.keys(held).length > 0; }
    function flush() {
      var work = tasks; tasks = {};
      var geometry = dirty; dirty = false;
      if (geometry && typeof freeIdleRecenter === "function") {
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
      pending = false; top = t;
      if (cancelNative) { cancelNative = false; set(t, "cancel", { force: true, knownTop: t }); attributed = true; }
      if (jump && now() > jump.until) {
        mode = measured ? "READING" : "IDLE"; endJump("cap");
        if (timer) clearTimeout(timer);
        timer = 0; attributed = true; flush();
      }
      if (jump && jump.intent === intent) {
        if (Math.abs(t - jump.top) <= 1) {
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
      if (Math.abs(t - before) < 0.5 && !opt.force) return false;
      expected.push({ top: t, at: now(), why: why, session: epoch, intent: intent });
      if (expected.length > 8) expected.shift();
      api.last = why;
      if (opt.behavior === "smooth" || opt.force) col.scrollTo({ top: t, behavior: opt.behavior === "smooth" ? "smooth" : "instant" });
      else col.scrollTop = t;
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
      intent++; held = {}; drag = null;
      if (pinHandle) pinHandle.end();
      if (timer) clearTimeout(timer);
      timer = 0; mode = "READING";
      var from = typeof opt.knownTop === "number" ? opt.knownTop : top;
      var smooth = opt.behavior === "smooth";
      set(t, "jump", opt);
      if (smooth && Math.abs(from - t) > 1) {
        mode = "JUMPING";
        jump = { top: Math.max(0, Math.min(max, t)), low: Math.min(from, t), high: Math.max(from, t), intent: intent, until: now() + 2000, pin: opt.pin !== false, onEnd: opt.onEnd };
        arm(2000);
      } else { mode = !measured ? "IDLE" : opt.pin === false ? "READING" : "PINNED"; flush(); if (opt.onEnd) opt.onEnd("landed"); }
      return true;
    }
    function scrollEnd(e) {
      if (e && e.target !== col) return;
      // Settlement happens in a frame: scrollend itself cannot read geometry.
      if (mode === "GESTURING" && !holding()) { endPending = true; schedule(); }
    }
    function dispose() {
      endJump("reset");
      if (pinHandle) pinHandle.end();
      epoch++; intent++;
      listeners.splice(0).forEach(function (off) { off(); });
      if (timer) clearTimeout(timer);
      if (frame) cancelAnimationFrame(frame);
      if (dragFrame) cancelAnimationFrame(dragFrame);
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
      var h = { session: epoch, intent: intent, reason: reason, ref: ref, offset: offset, done: false };
      handles.add(h); depth++; return h;
    }
    function commitUpdate(h, apply) {
      if (!handles.has(h) || h.done || h.session !== epoch) return;
      h.done = true; handles.delete(h); depth--;
      if (apply && h.intent === intent && mode !== "GESTURING" && mode !== "JUMPING") apply();
    }
    function keep(node, opt, inspect, ref, offset) {
      if (opt.capture === false) return inspect;
      var h = beginUpdate("history", ref, offset);
      inspect.apply = function () { commitUpdate(h, function () {
        if (!ref || ref.isConnected === false) return;
        var delta = ref.getBoundingClientRect().top - offset;
        if (Math.abs(delta) >= 0.5) set(col.scrollTop + delta, "history", { knownTop: col.scrollTop, max: col.scrollHeight - col.clientHeight });
      }); };
      inspect.end = function () { commitUpdate(h); };
      return inspect;
    }
    function restoreNode(el, offset) {
      if (!col) return false;
      var anchor = window.WsBoardAnchor;
      if (!anchor || !anchor.settle) return false;
      if (!el || !el.isConnected || !col.contains(el) || !anchor.free || !anchor.free()) { anchor.settle(); return false; }
      var hasOffset = typeof offset === "number" && isFinite(offset);
      var info = anchor.windowInfo(), idx = info.indexOf ? info.indexOf(el) : -1;
      if (idx >= 0 && (idx < info.start || idx > info.end) && anchor.select) {
        if (anchor.select(el, { keep: true, fullVirtual: true, jumpOffset: hasOffset ? offset : undefined })) return true;
      }
      anchor.settle();
      info = anchor.windowInfo();
      var y = info.posOf(el);
      if (typeof y === "number" && hasOffset) {
        var h = info.heightOf(el);
        if (offset < 0 && -offset >= h - 1) offset = -Math.max(0, h - 120);
        set(Math.round(y - offset), "geometry", { knownTop: col.scrollTop, max: col.scrollHeight - col.clientHeight });
        return true;
      }
      if (anchor.visibleCards && anchor.visibleCards().indexOf(el) >= 0) return true;
      return !!(anchor.select && anchor.select(el, { keep: true, fullVirtual: true, jumpOffset: hasOffset ? offset : undefined }));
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
    api.measure = function (t, bound) { top = api.sampledTop = t; max = Math.max(0, bound); measured = true; if (mode === "IDLE") mode = "READING"; };
    api.bounds = function (bound) { max = Math.max(0, bound); };
    api.suspend = function () { mode = "IDLE"; held = {}; drag = null; contact = null; endJump("hidden"); if (timer) clearTimeout(timer); timer = 0; };
    api.bind = bind; api.dispose = dispose; api.owns = function (n) { return !!col && n === col; };
    api.set = set; api.jump = navigate; api.sample = sample; api.input = input; api.release = release;
    api.active = function () { return mode === "GESTURING"; };
    api.blocked = function () { return mode === "GESTURING" || mode === "JUMPING"; };
    api.hold = function (key, fn) { if (!api.blocked()) return false; if (key === "idle" || key === "geometry") dirty = true; else tasks[key] = fn; return true; };
    api.ready = function () { return measured && (mode === "READING" || mode === "PINNED"); };
    api.state = function () { return mode === "PINNED" && typeof freePin !== "undefined" && !freePin ? "READING" : mode; };
    api.keeping = function () { return depth ? api : null; };
    api.beginUpdate = beginUpdate; api.commitUpdate = commitUpdate; api.keep = keep; api.pin = pin; api.restoreNode = restoreNode;
    api.applyGeometryDelta = function () { dirty = true; };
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
  var BoardScroll = createBoardScroll();
  window.WsBoardScroll = BoardScroll;
  function boardGestureActive() { return BoardScroll.active(); }
  function boardGestureHold(key, fn) { return BoardScroll.hold(key, fn); }
  function boardGestureInit(col) { return BoardScroll.bind(col); }
  function boardGestureDispose() { BoardScroll.dispose(); }
