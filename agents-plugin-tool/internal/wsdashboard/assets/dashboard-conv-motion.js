  // WsConvMotion v3: the conversation-motion DOM adapter. Entry strokes, the
  // thinking cloud and spawn butterflies are simulated and rastered by the
  // DOM-free engine (frontend/src/conv-motion, bundled as the classic bridge
  // WsConvMotionCore in conv-motion-classic.mjs, loaded before this fragment)
  // behind a message port. This adapter owns every DOM read (geometry on
  // dirty events only, theme and pane visibility on attribute events) and
  // every DOM write (classList, WAAPI, overlay visibility), and never touches
  // the canvas 2D context: the port resolves it. With the bridge's createPort
  // the engine runs in the document's persistent worker on the transferred
  // canvas (no main-thread frames; geometry is measured on dirty events
  // through wsReadPhase), else on this thread. Without the bridge (no-Node
  // build) the canvas stays static, like reduced motion, while spawn
  // decoration still runs.
  // Counter-only snapshots retain a single restrained in-place pulse at the
  // live spinner when no individual calls were published.
  var WsConvMotion = (function () {
    var CORE_VERSION = 1;
    var Core = (function () {
      var c = typeof WsConvMotionCore !== "undefined" ? WsConvMotionCore : (typeof window !== "undefined" ? window.WsConvMotionCore : null);
      return c && c.version === CORE_VERSION && typeof c.createLocalPort === "function" ? c : null;
    })();
    var DEFAULT_STALE_MS = 90000; // wslive.StaleAfterBeats (3) * HeartbeatInterval (30s)
    var LEASE_OWNER = "conv-motion";
    var rowSlot = Symbol("motion row");

    function classifyTool(name) { return Core ? Core.classifyTool(name) : "file"; }
    function isToolInk(kind) { return Core ? Core.isToolInk(kind) : kind === "tool"; }

    function createEngine(opts) {
      opts = opts || {};
      var d = opts.doc || (typeof doc !== "undefined" ? doc : (typeof document !== "undefined" ? document : null));
      var win = opts.win || (typeof window !== "undefined" ? window : null);
      var rt = opts.root || (d && d.documentElement) || null;
      var convoEl = opts.convo || (d && d.getElementById("convo")) || null;
      var gridEl = opts.grid || (d && d.getElementById("grid")) || null;
      var staleMs = typeof opts.staleMs === "number" && opts.staleMs > 0 ? opts.staleMs : DEFAULT_STALE_MS;
      var nowFn = typeof opts.now === "function" ? opts.now : function () { return Date.now(); };
      var perfNow = typeof opts.perfNow === "function" ? opts.perfNow : function () {
        return win && win.performance && typeof win.performance.now === "function" ? win.performance.now() : nowFn();
      };
      var rng = typeof opts.rng === "function" ? opts.rng : Math.random;
      var onMute = typeof opts.onMute === "function" ? opts.onMute : function () {
        if (typeof setExtraMotion === "function") setExtraMotion("off", true);
      };
      var tFn = typeof opts.t === "function" ? opts.t : function (k, fb) {
        if (typeof wsT === "function") {
          var v = wsT(k);
          if (v && v !== k) return v;
        }
        return fb;
      };

      var overlay = null;
      var canvas = opts.canvas || null;
      if (!canvas && d && convoEl) {
        var host = convoEl.parentNode;
        if (host) {
          overlay = d.createElement("div");
          overlay.className = "d-conv-motion-overlay";
          overlay.setAttribute("aria-hidden", "true");
          overlay.hidden = true;
          canvas = d.createElement("canvas");
          canvas.className = "d-conv-motion-canvas";
          canvas.setAttribute("aria-hidden", "true");
          canvas.hidden = true;
          overlay.appendChild(canvas);
          host.appendChild(overlay);
        }
      }

      var mql = opts.reducedMotionMedia || (win && win.matchMedia ? win.matchMedia("(prefers-reduced-motion: reduce)") : null);
      var reducedMotion = !!(mql && mql.matches);
      var enabled = opts.enabled !== undefined ? !!opts.enabled : (typeof extraMotion !== "undefined" ? !!extraMotion : rt?.getAttribute("data-extra-motion") !== "off");
      var hidden = opts.hidden !== undefined ? !!opts.hidden : (!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden) || isAnimationPaused());
      var returnSettleMs = typeof opts.returnSettleMs === "number" && opts.returnSettleMs >= 0 ? opts.returnSettleMs : 1500;
      var returnQuietUntil = 0;
      var stale = false;
      var staleTimer = 0;
      var leaseSuspended = false;

      // Loop mirror (from the port's loop messages) and dirty-only geometry.
      var loopActive = false;
      var scrollBound = false;
      var convoRO = null;
      var geomDirty = false;
      var geomQueued = null;

      // Observed live turn tracking
      var seeded = false;
      var lastTurn = "";
      var lastDone = 0;
      var lastFailed = 0;
      var lastExactTokens = 0;
      var lastTool = "";
      var lastPhase = "";
      var lastActivityAt = 0;
      var lastLiveStamp = 0;
      var turnToolRows = 0; // fresh per-call rows seen since the current turn began

      // Adapter-side mirrors of what the engine was told.
      var runnerMode = "idle"; // "idle" | "thinking" | "sway"
      var catId = "file";
      var anchor = { x: 28, y: 100, visible: false };
      var sent = { size: "", runner: "" };
      var gates = {};
      var docTheme = readTheme();
      var convoShown = isConvoShown();
      // In-flight strokes and flocks by engine id: the DOM side of each
      // (row, reveal animation, flashed badge, spawning group).
      // Mirror the core's oldest-first limits before asynchronous retirement.
      var MAX_ENTRIES = 12, MAX_SPAWNS = 6;
      var entries = new Map(), entriesByKey = new Map(), nextEntryId = 1;
      var spawns = new Map(), nextSpawnId = 1;

      function readTheme() {
        return rt && rt.getAttribute && rt.getAttribute("data-theme") === "light" ? "light" : "dark";
      }

      function isConvoShown() {
        if (opts.convoVisible !== undefined) return !!opts.convoVisible;
        if (!convoEl || (convoEl.closest && convoEl.closest("[data-cv-off]"))) return false;
        if (gridEl && gridEl.getAttribute) {
          var tab = gridEl.getAttribute("data-tab");
          if (tab === "board") {
            // In narrow/tabbed view, convo is hidden when data-tab="board".
            if (typeof convoVisible === "function") return !!convoVisible();
            if (convoEl.getBoundingClientRect) {
              var r = convoEl.getBoundingClientRect();
              return r.width > 0 && r.height > 0;
            }
          }
        }
        return true;
      }

      function canAnimate() {
        return !!port && enabled && !reducedMotion && !hidden && !leaseSuspended && !stale && convoShown;
      }

      // The engine runs in the worker: no main-thread frame hook measures
      // dirty geometry, so dirty events queue the read-phase pass directly.
      function offThread() {
        return !!port && port.mode === "worker";
      }

      function hasReadPhase() {
        return !!win && typeof win.wsReadPhase === "function" && typeof win.wsWritePhase === "function";
      }

      // Worker geometry can precede the first asynchronous loop report.
      function geometryDue() {
        return canAnimate() && (loopActive || (offThread() && (runnerMode !== "idle" || entries.size > 0 || spawns.size > 0)));
      }

      // Theme and pane visibility are re-read on events (mount, live syncs,
      // relayout, observed attribute changes), never per frame.
      function refreshDocState() {
        docTheme = readTheme();
        convoShown = isConvoShown();
      }

      function postGates(force) {
        if (!port) return;
        // A worker may still have an active loop report in transit.
        if (!canAnimate() && (loopActive || geomQueued)) applyLoop(false);
        var next = {
          theme: docTheme,
          enabled: enabled,
          reducedMotion: reducedMotion,
          stale: stale,
          visibility: !hidden && !leaseSuspended,
          convo: convoShown
        };
        if (force || gates.theme !== next.theme) port.post({ type: "theme", theme: next.theme });
        if (force || gates.enabled !== next.enabled) port.post({ type: "enabled", enabled: next.enabled });
        if (force || gates.reducedMotion !== next.reducedMotion) port.post({ type: "reducedMotion", reduced: next.reducedMotion });
        if (force || gates.stale !== next.stale) port.post({ type: "stale", stale: next.stale });
        if (force || gates.visibility !== next.visibility) port.post({ type: "visibility", visible: next.visibility });
        if (force || gates.convo !== next.convo) port.post({ type: "convo", shown: next.convo });
        gates = next;
      }

      function postRunner(reset, popIn) {
        if (!port) return;
        var key = runnerMode + "|" + catId;
        if (!reset && !popIn && key === sent.runner) return;
        sent.runner = key;
        port.post({ type: "runner", mode: runnerMode, catId: catId, reset: !!reset, popIn: popIn || null });
      }

      function clearStaleTimer() {
        if (staleTimer) { clearTimeout(staleTimer); staleTimer = 0; }
      }

      function armStaleTimer(delayMs) {
        clearStaleTimer();
        if (runnerMode === "idle") return;
        var wait = typeof delayMs === "number" ? Math.max(0, delayMs) : staleMs;
        staleTimer = setTimeout(function () {
          staleTimer = 0;
          if (runnerMode === "idle") return;
          stale = true;
          stopAllMotion();
          postGates();
          syncActivityDOM();
        }, wait);
      }

      // Geometry is measured once per dirty event: through the shared
      // scheduler read phase when it exists, else at the start of the next
      // engine frame (beforeFrame, local mode only). The worker port is used
      // only when the read phase exists, and its loop starts asynchronously,
      // so off-thread a dirty event also queues the read while motion is due.
      function cancelGeometry() {
        var job = geomQueued;
        geomQueued = null;
        geomDirty = false;
        if (!job) return;
        job.snapshot = null;
        if (job.read) job.read.cancel();
        if (job.write) job.write.cancel();
      }

      function markGeomDirty() {
        if (!geometryDue()) return;
        // Coalesce until measurement. A change after it supersedes the
        // pending write, even if that callback is already in a drain batch.
        if (geomQueued && geomDirty) return;
        if (geomQueued) cancelGeometry();
        geomDirty = true;
        if (!hasReadPhase()) return;
        var job = geomQueued = {};
        job.read = win.wsReadPhase(function () {
          if (geomQueued !== job) return;
          job.read = null;
          if (!geometryDue()) { cancelGeometry(); return; }
          geomDirty = false;
          job.snapshot = readGeometry();
          job.write = win.wsWritePhase(function () {
            if (geomQueued !== job) return;
            geomQueued = null;
            if (geometryDue()) applyGeometry(job.snapshot);
            job.snapshot = null;
          }, { owner: LEASE_OWNER, key: "geometry-post" });
        }, { owner: LEASE_OWNER, key: "geometry" });
      }

      function bindActiveListeners(on) {
        if (on === scrollBound) return;
        scrollBound = on;
        if (on) {
          if (convoEl && convoEl.addEventListener) convoEl.addEventListener("scroll", markGeomDirty, { passive: true });
          if (win && win.addEventListener) win.addEventListener("resize", markGeomDirty, { passive: true });
          if (convoEl && !convoRO) {
            var RO = (win && win.ResizeObserver) || (typeof ResizeObserver === "function" ? ResizeObserver : null);
            if (typeof RO === "function") {
              convoRO = new RO(markGeomDirty);
              convoRO.observe(convoEl);
            }
          }
        } else {
          if (convoEl && convoEl.removeEventListener) convoEl.removeEventListener("scroll", markGeomDirty);
          if (win && win.removeEventListener) win.removeEventListener("resize", markGeomDirty);
          if (convoRO) {
            convoRO.disconnect();
            convoRO = null;
          }
        }
      }

      // Mirrors the engine loop: the overlay shows only while it runs, the
      // scroll/resize listeners bind only then, and the activity lease counts
      // one frame source.
      function applyLoop(active) {
        var was = loopActive;
        loopActive = !!active && canAnimate();
        if (!loopActive) cancelGeometry();
        if (overlay) overlay.hidden = !loopActive;
        if (canvas) canvas.hidden = !loopActive;
        bindActiveListeners(loopActive);
        if (lease) lease.setCount("raf", loopActive ? 1 : 0);
        if (loopActive && !was) markGeomDirty();
      }

      function retireRec(rec) {
        entries.delete(rec.id);
        if (rec.key) entriesByKey.delete(rec.key);
        rec.reveal?.cancel?.();
        rec.flash?.classList?.remove?.("d-motion-tok-flash");
      }

      function onPortMessage(msg) {
        if (!msg || !port) return;
        var rec;
        switch (msg.type) {
          case "loop":
            applyLoop(msg.active);
            return;
          case "entryLanded":
            rec = entries.get(msg.id);
            if (rec && canAnimate() && rec.badgeEl && rec.badgeEl.classList) {
              rec.flash = rec.badgeEl;
              rec.flash.classList.add?.("d-motion-tok-flash");
            }
            return;
          case "entryRetired":
            rec = entries.get(msg.id);
            if (rec) retireRec(rec);
            return;
          case "spawnFxPlanned":
            rec = spawns.get(msg.id);
            if (!rec) return;
            // The badge lands the first swoop; with nothing to fly from it
            // pulses at once.
            pulseBadge(rec.hasTarget || anchor.visible ? Math.round(msg.firstDur * 1000) : 0, rec);
            return;
          case "spawnFxDone":
            spawns.delete(msg.id);
            return;
        }
      }

      // Drops every transient particle: the engine retires its strokes and
      // stops the loop (spawn WAAPI pulses die with the canvas particles).
      function stopAllMotion() {
        if (typeof ConvoScroll !== "undefined") ConvoScroll.finishGlide();
        cancelSpawnAnims();
        if (port) port.post({ type: "clear" });
        entries.forEach(retireRec);
        spawns.clear();
        applyLoop(false);
      }

      function isReturnSettling(now) {
        if (!returnQuietUntil) return false;
        if (now >= returnQuietUntil) {
          returnQuietUntil = 0;
          return false;
        }
        return true;
      }

      // Starts or stops the engine loop for the current state; urgent drops a
      // pending low-rate wait. Any wake while the loop runs re-measures once.
      function wake(urgent) {
        if (!port) return;
        postGates();
        port.post({ type: "wake", urgent: !!urgent });
        markGeomDirty();
      }

      // Revisions move keyed calls between live and completed turns. Seed on
      // mount and remember recent identities even while motion is disabled.
      var seen = new Map(), heldKeys = new Set(), seenCursor = null;
      var weakRows = typeof WeakRef === "function";
      var rowIndex = typeof WeakMap === "function" ? new WeakMap() : null, rowOwner = {};
      var liveStart = "", pendingStream = null, settledStream = null, settledEntry = "", abandonedStart = null;
      var rowSelector = ".wbupdate, .msg.user, .msg.fromlead, .mailline, .mail-notification, summary.au-row, .au-do-head, .au-hid.au-kind-subagent";
      // Without WeakRef, keep the last key on the object side of a weak
      // index. A row can outlive the scalar FIFO or be reused for another
      // key. Neither the index nor a private mark on a minimal host owns DOM.
      function rowState(row) {
        if (rowIndex) return rowIndex.get(row);
        var mark = row[rowSlot];
        return mark && mark.owner === rowOwner ? mark : null;
      }

      function markRow(row, key, held) {
        var mark = { owner: rowOwner, key: key, held: held };
        if (rowIndex) rowIndex.set(row, mark);
        else if (Object.isExtensible(row)) Object.defineProperty(row, rowSlot, { configurable: true, value: mark });
      }

      // Revisit at most four keys per insertion. Weak references preserve
      // mounted keys. Scalar history ages out in insertion order, skipping
      // active strokes in both cases.
      function pruneSeen() {
        for (var i = 0; i < 4 && seen.size >= 512; i++) {
          if (!seenCursor) seenCursor = seen.keys();
          var item = seenCursor.next();
          if (item.done) { seenCursor = null; break; }
          var key = item.value;
          if (entriesByKey.has(key)) {
            // A continuously advancing FIFO may never wrap. Requeue active
            // scalar keys so they can age out after retirement.
            if (!weakRows) { seen.delete(key); seen.set(key, 1); }
            continue;
          }
          var row = weakRows && seen.get(key).deref();
          if (!row || row.isConnected === false) {
            seen.delete(key);
            heldKeys.delete(key);
          }
        }
      }

      function rememberRow(key, row) {
        var ref = seen.get(key);
        if (!ref) pruneSeen();
        if (!ref || (weakRows && ref.deref() !== row)) seen.set(key, weakRows ? new WeakRef(row) : 1);
      }

      function queueEntry(row, play, fresh) {
        var call = row.getAttribute?.("data-call");
        var data = row.getAttribute?.("data-sumi");
        var entry = row.closest?.("[data-entry]");
        var key = call ? "call:" + call : row.getAttribute?.("data-key") || row.getAttribute?.("data-au-row-key");
        if (!key && row.hasAttribute?.("data-entry")) key = "entry:" + row.getAttribute?.("data-entry");
        if (!key && entry) key = "entry:" + entry.getAttribute?.("data-entry") + ":" + (row.getAttribute?.("data-reply-seg") || data || "row");
        if (row.hasAttribute?.("data-do-group")) {
          var group = row.getAttribute?.("data-do-group"), list = row.parentNode && row.parentNode.parentNode;
          // Inspector identity is shared across fragments; motion belongs to
          // the immutable first entry of each contiguous run.
          key = row.hasAttribute?.("data-do-frag") ? "fragment:" + row.getAttribute?.("data-do-frag") : "group:" + group;
          // The Go anchor changes from live to the first RingTools entry.
          // Its exact child calls retain their identities across that handoff.
          if (list && list.querySelectorAll) list.querySelectorAll(".au-do-child[data-do-id]").forEach(function (li) {
            if (li.getAttribute?.("data-do-id") !== group) return;
            var child = li.querySelector?.(".au-row[data-call]");
            if (!child) return;
            var childKey = "call:" + child.getAttribute?.("data-call");
            if (seen.has(childKey) || (!weakRows && rowState(child)?.key === childKey)) play = false;
          });
        }
        // Only segment zero carries the start. Even a known or stale row
        // identifies its following siblings without changing the pending turn.
        var live = row.hasAttribute?.("data-live-seg");
        if (live) {
          liveStart = row.getAttribute?.("data-live-start") || liveStart;
          var liveSegment = row.getAttribute?.("data-live-seg");
          key = "live:" + liveStart + ":" + liveSegment;
        }
        // A held outbox row is not a delivered turn. Delivery can reuse
        // the key or even the same node after scalar history has rotated.
        var prior = (!weakRows || !key) && rowState(row);
        var same = prior && prior.key === key;
        var known = same || (key && seen.has(key));
        var user = call == null && row.matches?.(".msg.user");
        var held = !!(user && row.classList?.contains?.("held"));
        if (user && !held && fresh && pendingStream &&
            (!known || heldKeys.has(key) || (same && prior.held))) {
          abandonedStart = pendingStream.start;
          pendingStream = null;
        }
        if ((!weakRows || !key) && (!same || prior.held !== held)) markRow(row, key, held);
        if (key) {
          rememberRow(key, row);
          if (held) heldKeys.add(key);
          else heldKeys.delete(key);
        }
        if (known) {
          // Record every replacement before returning, even in flight.
          var current = entriesByKey.get(key);
          if (current) current.row = row;
          return;
        }
        // Row eviction is independent of stream settlement. Keep the start
        // and segment indexes through empty ticks and bind them to one entry
        // even if its final content differs from every streamed snapshot.
        if (live) {
          if (liveStart === abandonedStart || (settledStream && liveStart === settledStream.start)) return;
          if (!pendingStream || liveStart !== pendingStream.start) {
            // History may seed a live stream on mount but cannot replace one.
            if (pendingStream && !fresh) return;
            if (pendingStream) abandonedStart = pendingStream.start;
            pendingStream = { start: liveStart, segments: new Set() };
          }
          if (pendingStream.segments.has(liveSegment)) return;
          pendingStream.segments.add(liveSegment);
        } else if (fresh && row.hasAttribute?.("data-reply-h")) {
          var replyEntry = (entry || row).getAttribute?.("data-entry");
          if (pendingStream && replyEntry && replyEntry !== settledEntry) {
            settledEntry = replyEntry;
            settledStream = pendingStream;
            pendingStream = null;
          }
          if (settledStream && replyEntry === settledEntry &&
              settledStream.segments.has(row.getAttribute?.("data-reply-seg"))) return;
        }
        if (fresh && (call != null || row.matches?.("summary.au-row, .au-do-head"))) turnToolRows++;
        if (!play) return;
        var kind = data || (call != null ? "tool" : row.matches?.(".wbupdate") ? "wb" : row.matches?.(".user") ? "user" :
          row.matches?.(".fromlead") ? "lead" : row.matches?.(".agent-note, .child-report, .au-kind-subagent") ? "spawn" :
          row.matches?.(".mailline, .mail-notification") ? (row.matches?.(".sent") ? "send" : "recv") : "tool");
        if (entries.size >= MAX_ENTRIES) retireRec(entries.values().next().value);
        var rec = { id: nextEntryId++, row: row, key: key, kind: kind, tool: isToolInk(kind), reveal: null, flash: null, badgeEl: null };
        if (kind === "user" || kind === "lead") {
          // Clip the paint, never animate the row's measured height.
          if (row.animate) rec.reveal = row.animate([
            { opacity: 0, clipPath: "inset(92% 0 0)" },
            { opacity: 1, clipPath: "inset(0 0 0)" }
          ], { duration: 340, easing: "cubic-bezier(.22,1,.36,1)" });
          if (typeof ConvoScroll !== "undefined") ConvoScroll.glideToBottom();
        }
        entries.set(rec.id, rec);
        if (key) entriesByKey.set(key, rec);
        port.post({ type: "arrival", id: rec.id, kind: kind, braid: kind === "wsdo" || row.hasAttribute?.("data-do-inner") });
      }

      function syncEntries(roots, animate) {
        var wasShown = convoShown;
        refreshDocState();
        var play = animate && canAnimate() && !isReturnSettling(nowFn()) &&
          (typeof ConvoScroll === "undefined" || ConvoScroll.following());
        if (pendingStream) liveStart = pendingStream.start;
        roots.forEach(function (root) {
          if (root?.matches?.(rowSelector) || (!root?.matches && root?.getAttribute?.("data-call"))) queueEntry(root, play, animate);
          root?.querySelectorAll?.(rowSelector)?.forEach(function (row) { queueEntry(row, play, animate); });
        });
        if (entries.size || wasShown !== convoShown) wake(true);
      }

      // --- ws/do subagent spawn FX ---
      // One-shot canvas butterflies from the spawning ws/do row toward
      // #sbadge plus finite WAAPI pulses. The engine plans and flies them on
      // its frame loop, so canAnimate(), stale, hidden and reduced-motion
      // gating all apply.
      var spawnFxLastAt = 0;
      function isAnimationPaused() {
        return !!(rt && rt.hasAttribute && rt.hasAttribute("data-animation-paused"));
      }
      function spawnBlockReason() {
        if (!enabled) return "motion-off";
        if (reducedMotion) return "reduced-motion";
        if (isAnimationPaused()) return "paused";
        if (hidden || leaseSuspended) return "hidden";
        if (stale) return "stale";
        if (!convoShown) return "convo-hidden";
        if (!port) return "static";
        return "";
      }
      // Every spawn WAAPI pulse is retained here until it finishes, so hide,
      // pause, reset, conversation switch and destroy can cancel it.
      // Keyframes animate transform/opacity only (compositor-only motion).
      var spawnAnims = new Set();
      function oneShot(el, frames, timing) {
        if (!el || typeof el.animate !== "function") return null;
        var anim = null;
        try { anim = el.animate(frames, timing); } catch (e) { return null; }
        if (!anim) return null;
        spawnAnims.add(anim);
        var drop = function () { spawnAnims.delete(anim); };
        anim.onfinish = drop;
        anim.oncancel = drop;
        return anim;
      }
      function cancelSpawnAnim(anim) {
        if (!spawnAnims.delete(anim)) return;
        try { anim.cancel(); } catch (e) { /* already gone */ }
      }
      function cancelSpawnAnims() {
        spawnAnims.forEach(cancelSpawnAnim);
      }
      // #sbadge breathes softly as the swoop lands.
      function pulseSpawnBadge(delayMs) {
        return pulseBadge(delayMs, null);
      }
      function pulseBadge(delayMs, fx) {
        if (spawnBlockReason()) return false;
        var badge = d && d.getElementById ? d.getElementById("sbadge") : null;
        if (!badge || badge.hidden) return false;
        var frames = [{ opacity: 1, transform: "scale(1)" }, { opacity: .62, transform: "scale(1.04)", offset: .4 }, { opacity: 1, transform: "scale(1)" }];
        var anim = oneShot(badge, frames, { duration: 1100, delay: Math.max(0, delayMs || 0), easing: "cubic-bezier(.22,1,.36,1)" });
        if (fx) fx.badgePulse = anim;
        return true;
      }
      // Largest launch-ring radius (px); anchors keep this clearance from
      // the canvas edges (the engine applies it).
      // The visible row of a spawning ws/do: a grouped head, or the flat
      // summary row of an ungrouped call (Gemini mcp_ws_do).
      function spawnHeadEl(el) {
        if (!el || !el.querySelector) return el || null;
        return el.querySelector(".au-do-head") || el.querySelector("summary.au-row") || el;
      }
      // The spawning row breathes (opacity only).
      function pulseSpawnGroup(group) {
        var head = spawnHeadEl(group);
        if (!head) return;
        return oneShot(head, [{ opacity: 1 }, { opacity: .55, offset: .3 }, { opacity: 1 }], { duration: 950, easing: "cubic-bezier(.22,1,.36,1)" });
      }
      // Play one spawn effect. target is a spawning ws/do li (grouped or
      // flat); null anchors on the live activity spinner when it is visible
      // and otherwise plays only the #sbadge pulse. Returns false when
      // motion is gated off; spawnBlockReason() names why. The engine draws
      // each butterfly's trajectory from its motion bag and answers with
      // spawnFxPlanned, which times the #sbadge pulse.
      function spawnFX(target, info) {
        if (spawnBlockReason()) return false;
        var count = Math.max(1, Math.min(9, (info && info.count) || 1));
        var id = nextSpawnId++;
        if (spawns.size >= MAX_SPAWNS) {
          var old = spawns.values().next().value;
          spawns.delete(old.id);
          cancelSpawnAnim(old.groupPulse);
          cancelSpawnAnim(old.badgePulse);
        }
        var fx = { id: id, el: target || null, hasTarget: !!target };
        spawns.set(id, fx);
        spawnFxLastAt = nowFn();
        if (target) fx.groupPulse = pulseSpawnGroup(target);
        port.post({ type: "spawnFx", id: id, count: count, hasTarget: !!target });
        wake(true);
        return true;
      }

      function findLiveRegion() {
        return opts.convlive || (d && d.getElementById("r-convlive")) || null;
      }

      // Single batched DOM measurement pass: reads only, returns plain data
      // (plus the badge elements the adapter flashes on landing).
      function readGeometry() {
        if (!canvas || !canvas.getBoundingClientRect) return null;
        var hostRect = (convoEl && convoEl.getBoundingClientRect) ? convoEl.getBoundingClientRect() : canvas.getBoundingClientRect();
        var cRect = canvas.getBoundingClientRect();
        var base = (cRect.width > 0 && cRect.height > 0) ? cRect : hostRect;
        var w = Math.max(0, Math.round(base.width));
        var h = Math.max(0, Math.round(base.height));
        var dpr = Math.min(2, (win && win.devicePixelRatio) || 1);

        var liveReg = findLiveRegion();
        var actEl = liveReg && liveReg.querySelector ? liveReg.querySelector(".clive .activity") : null;
        var spinEl = actEl && actEl.querySelector ? actEl.querySelector(".spin") : null;
        var anchorRect = spinEl && spinEl.getBoundingClientRect ? spinEl.getBoundingClientRect() : (actEl && actEl.getBoundingClientRect ? actEl.getBoundingClientRect() : null);

        // The anchor comes first, against this pass's measured height: the
        // spawn launch falls back to it when no spawning row is on screen.
        var ax = anchor.x, ay = anchor.y, vis = false;
        if (anchorRect && anchorRect.width > 0) {
          ax = anchorRect.left + anchorRect.width * 0.5 - base.left;
          ay = anchorRect.top + anchorRect.height * 0.5 - base.top;
          vis = ay > -40 && ay < h + 40;
        }
        return {
          w: w, h: h, dpr: dpr,
          anchorX: ax, anchorY: ay, anchorVisible: vis,
          entries: readEntries(base),
          spawnFx: readSpawnFx(base, ax, ay, vis)
        };
      }

      function readEntries(base) {
        var out = [];
        entries.forEach(function (rec) {
          var row = rec.row;
          if (!row.isConnected || !row.getBoundingClientRect) {
            out.push({ id: rec.id, gone: true, visible: false, left: 0, width: 0, x: 0, y: 0, badge: false, label: "", el: null });
            return;
          }
          var badge = rec.tool && row.querySelector && (row.querySelector(".au-tok:not(:empty)") || row.querySelector(".au-dur:not(:empty)"));
          if (badge && !badge.getBoundingClientRect) badge = null;
          var rect = (badge || row).getBoundingClientRect();
          var left = rect.left - base.left;
          var top = rect.top - base.top, bottom = top + rect.height;
          out.push({
            id: rec.id, gone: false,
            visible: rect.width > 0 && rect.height > 0 && top < base.height && bottom > 0,
            left: left, width: rect.width,
            x: left + (badge ? rect.width / 2 : rec.kind === "spawn" ? 23 : rect.width - 34),
            y: (Math.max(0, top) + Math.min(base.height, bottom)) / 2,
            badge: !!badge,
            label: badge ? String(badge.textContent || "").trim() : "",
            el: badge || null
          });
        });
        return out;
      }

      function readSpawnFx(base, anchorX, anchorY, anchorVisible) {
        var out = [];
        if (!spawns.size) return out;
        var badge = d && d.getElementById ? d.getElementById("sbadge") : null;
        var b = badge && !badge.hidden && badge.getBoundingClientRect ? badge.getBoundingClientRect() : null;
        var bw = Math.max(20, base.width), bh = Math.max(20, base.height);
        var tx = b && b.width > 0 ? b.left + b.width / 2 - base.left : bw - 48;
        var ty = b && b.width > 0 ? b.top + b.height / 2 - base.top : 10;
        // The arrival ring only draws when the badge sits inside the canvas;
        // a ring clamped to the canvas edge reads as a clipped smudge.
        var badgeIn = !!(b && b.width > 0 && tx >= 14 && tx <= bw - 14 && ty >= 14 && ty <= bh - 14);
        spawns.forEach(function (fx) {
          var el = fx.el && fx.el.isConnected !== false ? fx.el : null;
          var head = spawnHeadEl(el);
          var r = head && head.getBoundingClientRect ? head.getBoundingClientRect() : null;
          var top = r ? r.top - base.top : 0;
          var onScreen = !!(r && r.width > 0 && r.height > 0 && top >= 0 && top + r.height <= bh);
          var px = 0, py = 0, visible = true;
          // Launch from the row's robot badges when they are laid out.
          var bots = onScreen && head.querySelector ? head.querySelector(".d-wsdp-robots:not([hidden])") : null;
          var br = bots && bots.getBoundingClientRect ? bots.getBoundingClientRect() : null;
          if (br && br.width > 0 && br.height > 0) {
            px = br.left - base.left + br.width / 2; py = br.top - base.top + br.height / 2;
          } else if (onScreen) {
            px = r.left - base.left + Math.min(24, r.width / 2); py = top + r.height / 2;
          } else if (!fx.el && anchorVisible) {
            // No spawning row on screen: the live activity spinner only.
            px = anchorX; py = anchorY;
          } else {
            // Never an arbitrary point over unrelated cards; #sbadge's
            // one-shot pulse carries the effect alone.
            visible = false;
          }
          out.push({ id: fx.id, gone: !!(fx.el && fx.el.isConnected === false), visible: visible, ax: px, ay: py, tx: tx, ty: ty, badgeIn: badgeIn, bw: bw, bh: bh });
        });
        return out;
      }

      // Posts one measured pass: geometry first, then the canvas size (the
      // engine resizes the backing store after every read above).
      function applyGeometry(g) {
        if (!g) { anchor.visible = false; return; }
        anchor.x = g.anchorX;
        anchor.y = g.anchorY;
        anchor.visible = g.anchorVisible;
        var plain = g.entries.map(function (e) {
          var rec = entries.get(e.id);
          if (rec) rec.badgeEl = e.el;
          return { id: e.id, gone: e.gone, visible: e.visible, left: e.left, width: e.width, x: e.x, y: e.y, badge: e.badge, label: e.label };
        });
        if (!port) return;
        port.post({ type: "geometry", anchorX: g.anchorX, anchorY: g.anchorY, anchorVisible: g.anchorVisible, entries: plain, spawnFx: g.spawnFx });
        var sizeKey = g.w + "x" + g.h + "@" + g.dpr;
        if (g.w > 0 && g.h > 0 && sizeKey !== sent.size) {
          sent.size = sizeKey;
          port.post({ type: "size", width: g.w, height: g.h, dpr: g.dpr });
        }
      }

      function measureGeometry() {
        cancelGeometry();
        applyGeometry(readGeometry());
      }

      // Counter-only completion feedback: one compact ring on the live spinner.
      // Never travels, never targets other rows, never fires offscreen.
      function pulseAnchor(mode) {
        if (!canAnimate()) return false;
        measureGeometry();
        if (!anchor.visible) return false;
        port.post({ type: "pulse", fail: mode === "fail" });
        return true;
      }

      function syncActivityDOM() {
        var liveReg = findLiveRegion();
        if (!liveReg || !liveReg.querySelector) return;
        var act = liveReg.querySelector(".clive .activity");
        if (!act) return;
        var cat = runnerMode === "thinking" ? "thinking" : (catId || "file");
        act.setAttribute("data-motion-cat", cat);
        var active = canAnimate() && runnerMode !== "idle";
        var muteBtn = act.querySelector("[data-motion-mute]");
        if (active) {
          act.setAttribute("data-motion-active", "1");
          act.removeAttribute("data-motion-fallback");
          if (!muteBtn && d && d.createElement) {
            muteBtn = d.createElement("button");
            muteBtn.type = "button";
            muteBtn.className = "d-motion-mute d-hold-btn";
            muteBtn.setAttribute("data-motion-mute", "1");
            muteBtn.setAttribute("data-hold-mode", "bar");
            muteBtn.textContent = tFn("js.motion.off", "Turn off motion");
            muteBtn.title = tFn("js.motion.off.title", "Hold 1s to turn off Extra Motion (re-enable in Settings)");
            muteBtn.setAttribute("aria-label", muteBtn.title);
            act.appendChild(muteBtn);
          }
        } else {
          act.removeAttribute("data-motion-active");
          act.setAttribute("data-motion-fallback", "1");
          if (muteBtn && muteBtn.parentNode) muteBtn.parentNode.removeChild(muteBtn);
        }
      }

      function readExactTurnTokens(clive) {
        return clive ? Math.max(0, parseInt(clive.getAttribute("data-turn-tokens") || "0", 10) || 0) : 0;
      }

      function observe(snap) {
        var phase = snap.phase || "";
        var tool = snap.tool || "";
        var done = snap.done || 0;
        var failed = snap.failed || 0;
        var turn = snap.turn || "";
        var exactTokens = snap.exactTokens || 0;
        var activityAt = snap.activityAt || 0;
        var hasActivity = !!snap.hasActivity;

        refreshDocState();
        var now = nowFn();
        var settling = isReturnSettling(now);
        var age = activityAt > 0 ? Math.max(0, now - activityAt) : 0;
        var isAlreadyStale = activityAt > 0 && age >= staleMs;
        var remainingStaleMs = activityAt > 0 ? Math.max(0, staleMs - age) : staleMs;

        var changed = phase !== lastPhase || tool !== lastTool || done !== lastDone || failed !== lastFailed || exactTokens !== lastExactTokens || activityAt !== lastActivityAt || turn !== lastTurn;
        if (changed) {
          lastLiveStamp = now;
          stale = isAlreadyStale;
          if (stale) {
            clearStaleTimer();
            stopAllMotion();
          }
        } else if (!stale && isAlreadyStale) {
          stale = true;
          clearStaleTimer();
          stopAllMotion();
        }
        postGates();

        // A finished turn must not leave later (possibly turnless) turns suppressed.
        if (phase === "idle" && lastPhase !== "idle") turnToolRows = 0;
        var completedCount = 0;
        if (!seeded || settling || (turn && turn !== lastTurn) || done < lastDone || failed < lastFailed) {
          seeded = true;
          if (turn !== lastTurn) turnToolRows = 0;
          lastTurn = turn;
          lastDone = done;
          lastFailed = failed;
          lastExactTokens = exactTokens;
        } else {
          var deltaDone = Math.max(0, done - lastDone);
          var deltaFailed = Math.max(0, failed - lastFailed);
          completedCount = deltaDone + deltaFailed;
          if (exactTokens > lastExactTokens) lastExactTokens = exactTokens;
          // Counter-only feedback: skip when per-call rows already animated this
          // turn. Failures still pulse once (arrivals paint every tool in ok ink).
          var rowsCovered = snap.hasRows || turnToolRows > 0;
          if (deltaFailed > 0) pulseAnchor("fail");
          else if (deltaDone > 0 && !rowsCovered) pulseAnchor("ok");
          lastDone = done;
          lastFailed = failed;
          if (turn) lastTurn = turn;
        }

        var prevMode = runnerMode;
        if (hasActivity && phase === "thinking") {
          if (runnerMode !== "thinking") {
            runnerMode = "thinking";
            catId = "thinking";
            postRunner(true, null);
          }
          if (!stale && (changed || !staleTimer)) armStaleTimer(remainingStaleMs);
        } else if (hasActivity && phase === "tool") {
          var nextCat = classifyTool(tool);
          var newTool = runnerMode !== "sway" || tool !== lastTool || completedCount > 0;
          var popIn = null;
          catId = nextCat;
          if (newTool) {
            runnerMode = "sway";
            if (canAnimate() && !settling) {
              // The pop-in drops leave from the freshly measured spinner.
              measureGeometry();
              popIn = { cloudCondense: prevMode === "thinking" };
            }
          }
          postRunner(newTool, popIn);
          if (!stale && (changed || !staleTimer)) armStaleTimer(remainingStaleMs);
        } else {
          runnerMode = "idle";
          postRunner(false, null);
          clearStaleTimer();
        }

        lastPhase = phase;
        lastTool = tool;
        lastActivityAt = activityAt;
        syncActivityDOM();
        wake(false);
      }

      function syncFromDOM() {
        var liveReg = findLiveRegion();
        var clive = liveReg && liveReg.querySelector ? liveReg.querySelector(".clive") : null;
        if (!clive) {
          observe({ phase: "idle", hasActivity: false });
          return;
        }
        observe({
          phase: clive.getAttribute("data-phase") || "",
          tool: clive.getAttribute("data-tool") || "",
          done: parseInt(clive.getAttribute("data-done") || "0", 10) || 0,
          failed: parseInt(clive.getAttribute("data-failed") || "0", 10) || 0,
          turn: clive.getAttribute("data-turn") || "",
          exactTokens: readExactTurnTokens(clive),
          activityAt: parseInt(clive.getAttribute("data-activity-at") || "0", 10) || 0,
          hasRows: !!clive.querySelector("summary.au-row"),
          hasActivity: !!(clive.querySelector && clive.querySelector(".activity"))
        });
      }

      function setEnabled(on) {
        var next = !!on;
        if (next === enabled) return;
        enabled = next;
        if (!enabled) {
          stopAllMotion();
        } else {
          var now = nowFn();
          var age = lastActivityAt > 0 ? Math.max(0, now - lastActivityAt) : 0;
          stale = lastActivityAt > 0 && age >= staleMs;
          if (stale) {
            clearStaleTimer();
            stopAllMotion();
          } else if (runnerMode !== "idle") {
            armStaleTimer(lastActivityAt > 0 ? Math.max(0, staleMs - age) : staleMs);
          }
        }
        postGates();
        syncActivityDOM();
        wake(false);
      }

      function setHidden(isHidden) {
        var next = !!isHidden;
        if (next === hidden) return;
        hidden = next;
        if (hidden) {
          returnQuietUntil = 0;
          stopAllMotion();
          postGates();
        } else {
          stopAllMotion();
          seeded = false;
          returnQuietUntil = returnSettleMs > 0 ? nowFn() + returnSettleMs : 0;
          wake(false);
        }
      }

      function setReducedMotion(isReduced) {
        var next = !!isReduced;
        if (next === reducedMotion) return;
        reducedMotion = next;
        if (reducedMotion) stopAllMotion();
        postGates();
        syncActivityDOM();
        wake(false);
      }

      function relayout() {
        refreshDocState();
        markGeomDirty();
        syncActivityDOM();
        wake(false);
      }

      // Single short clicks must NEVER turn off Extra Motion (accidental clicks
      // near the live thinking indicator are why this guard exists): the mute
      // pill is gated behind the shared 1-second press-and-hold controller
      // (WsHoldConfirm, injected into every frame before this bundle). Fail
      // closed when the controller is absent - a plain click then does nothing.
      var holdCtrl = null;
      if (win && win.WsHoldConfirm && typeof win.WsHoldConfirm.delegate === "function" && d && d.addEventListener) {
        holdCtrl = win.WsHoldConfirm.delegate(d, "[data-motion-mute]", {
          mode: "bar",
          duration: 1000,
          onConfirm: function () { setEnabled(false); onMute(); }
        });
      }

      function handleExtraMotionEvent(e) {
        if (e && e.detail && typeof e.detail.enabled === "boolean") setEnabled(e.detail.enabled);
      }

      // The page-visibility pause (:root[data-animation-paused], announced by
      // ws-page-visibility) suspends motion like a hidden tab does.
      function handleVisibilityEvent() {
        setHidden(!!(d && d.hidden) || (typeof shHidden !== "undefined" && !!shHidden) || isAnimationPaused());
      }

      function handleReducedMotionChange(e) {
        setReducedMotion(!!(e && e.matches));
      }

      // Theme, tab layout and data-cv-off arrive as attribute events (the
      // shared document mutation hub when present), never per-frame reads.
      function handleDocAttributes() {
        var was = convoShown;
        refreshDocState();
        postGates();
        if (was !== convoShown) syncActivityDOM();
        wake(false);
      }
      var stopDocWatch = null;
      if (rt) {
        var watchOpts = { attributes: true, subtree: true, attributeFilter: ["data-theme", "data-tab", "data-cv-off"] };
        var hub = win && win.__wsDocMutationHub;
        if (hub && hub.version === 1 && typeof hub.subscribe === "function") {
          stopDocWatch = hub.subscribe({ root: rt, options: watchOpts, callback: handleDocAttributes });
        } else if (typeof MutationObserver === "function") {
          var docMO = new MutationObserver(handleDocAttributes);
          docMO.observe(rt, watchOpts);
          stopDocWatch = function () { docMO.disconnect(); };
        }
      }

      if (d && d.addEventListener) {
        d.addEventListener("ws-extra-motion", handleExtraMotionEvent);
        d.addEventListener("visibilitychange", handleVisibilityEvent);
        d.addEventListener("ws-page-visibility", handleVisibilityEvent);
      }
      if (mql && mql.addEventListener) mql.addEventListener("change", handleReducedMotionChange);

      // The engine port. createPort hands the canvas to the document's
      // persistent worker (one per document, receiving each remounted canvas)
      // when it can, else runs the DOM-free core on this thread's frames; the
      // port then is the only code that resolves the canvas 2D context. The
      // worker needs the read phase for dirty geometry, and injected frame
      // functions (tests) keep the engine local. A worker failure swaps the
      // stranded canvas for a fresh element (onCanvasReplaced) and continues
      // locally.
      var makePort = Core ? (typeof Core.createPort === "function" ? Core.createPort : Core.createLocalPort) : null;
      var port = makePort ? makePort(canvas, {
        frames: opts,
        win: win,
        workerHost: hasReadPhase() && typeof opts.requestAnimationFrame !== "function" ? win : null,
        onCanvasReplaced: function (fresh) { canvas = fresh; },
        now: perfNow,
        setTimeout: function (cb, ms) { return setTimeout(cb, ms); },
        clearTimeout: function (id) { clearTimeout(id); },
        rng: rng,
        beforeFrame: function () { if (geomDirty && !geomQueued) measureGeometry(); }
      }, onPortMessage) : null;

      // The engine loop's activity lease: raf counts mirror the port's loop
      // messages, so a hidden surface visibly holds zero frame sources.
      var lease = null;
      if (port && win && win.wsActivityLease && typeof win.wsActivityLease.register === "function") {
        lease = win.wsActivityLease.register({
          owner: LEASE_OWNER,
          surface: "canvas-loop",
          releaseCondition: "document hidden or paused, Extra Motion off, reduced motion, stale live activity, conversation pane hidden, nothing animating, or engine destroyed",
          active: true,
          deferSync: true,
          onSuspend: function () { leaseSuspended = true; postGates(); },
          onActive: function () { leaseSuspended = false; postGates(); wake(false); }
        });
      }
      if (port) {
        port.post({ type: "canvas", canvas: null, width: 0, height: 0, dpr: 1 });
        postGates(true);
      }
      // A lease registered while inactive starts suspended without a transition.
      if (lease && typeof lease.sync === "function" && lease.sync() === false) {
        leaseSuspended = true;
        postGates();
      }

      function seedHistory() { syncEntries([convoEl], false); scanSpawns([convoEl], false, null); }
      if (d && d.addEventListener) d.addEventListener("ws-history-page", seedHistory);
      function destroy() {
        clearStaleTimer();
        stopAllMotion();
        seen.clear();
        heldKeys.clear();
        seenCursor = null;
        rowIndex = null;
        rowOwner = {};
        liveStart = settledEntry = "";
        pendingStream = settledStream = abandonedStart = null;
        if (d && d.removeEventListener) {
          d.removeEventListener("ws-history-page", seedHistory);
          d.removeEventListener("ws-extra-motion", handleExtraMotionEvent);
          d.removeEventListener("visibilitychange", handleVisibilityEvent);
          d.removeEventListener("ws-page-visibility", handleVisibilityEvent);
        }
        if (holdCtrl) holdCtrl.destroy();
        if (mql && mql.removeEventListener) mql.removeEventListener("change", handleReducedMotionChange);
        if (stopDocWatch) { stopDocWatch(); stopDocWatch = null; }
        if (port) { port.dispose(); port = null; }
        applyLoop(false);
        if (lease) { lease.dispose("conv-motion destroyed"); lease = null; }
        if (overlay && overlay.parentNode) overlay.parentNode.removeChild(overlay);
        else if (canvas && canvas.parentNode && !opts.canvas) canvas.parentNode.removeChild(canvas);
      }

      syncEntries([convoEl], false);
      scanSpawns([convoEl], false, null);
      return {
        spawnFX: spawnFX,
        pulseSpawnBadge: pulseSpawnBadge,
        spawnBlockReason: spawnBlockReason,
        lastSpawnFxAt: function () { return spawnFxLastAt; },
        // Drops in-flight spawn butterflies and their WAAPI pulses (reset).
        cancelSpawnFx: function () {
          cancelSpawnAnims();
          spawns.clear();
          if (port) port.post({ type: "cancelSpawnFx" });
          wake(false);
        },
        syncEntries: syncEntries,
        observe: observe,
        syncFromDOM: syncFromDOM,
        setEnabled: setEnabled,
        setHidden: setHidden,
        setReducedMotion: setReducedMotion,
        relayout: relayout,
        measureGeometry: measureGeometry,
        pulseAnchor: pulseAnchor,
        // Synchronous single engine step (tests and previews).
        stepFrame: function (dt) {
          if (port) port.post({ type: "frame", dt: dt });
        },
        getState: function () {
          var s = port ? port.inspect() : null;
          return {
            enabled: enabled,
            hidden: hidden,
            reducedMotion: reducedMotion,
            stale: stale,
            engine: port ? (port.mode || "local") : "static",
            rafActive: s ? s.rafActive : false,
            rafId: s ? s.rafId : 0,
            loopRate: s ? s.loopRate : "idle",
            runnerMode: s ? s.runnerMode : runnerMode,
            catId: s ? s.catId : catId,
            arrivals: s ? s.arrivals : [],
            impacts: s ? s.impacts : 0,
            popups: s ? s.popups : [],
            spawnFx: s ? s.spawnFx : [],
            spawnAnims: spawnAnims.size,
            anchorX: anchor.x,
            anchorY: anchor.y,
            canvasHidden: canvas ? !!canvas.hidden : true
          };
        },
        destroy: destroy
      };
    }

    // --- ws/do subagent spawn detection & decoration ---
    // A ws/do head (li.au-do-group > .au-do-head) owns the sibling
    // li.au-do-child rows sharing its data-do-id. Spawn children carry
    // data-sumi="spawn"; their ArgsPreview (pre.au-call-input) is raw input
    // JSON, possibly cut, or a one-line tool summary.

    function parseSpawnArgs(tool, text) {
      var src = String(text || "").trim();
      var info = { tool: String(tool || "").trim(), playbook: "", label: "", tier: "", count: 1, batch: false };
      var obj = null;
      if (src.charAt(0) === "{") {
        try { obj = JSON.parse(src); } catch (e) { obj = null; }
      }
      function pick(k) {
        if (obj && typeof obj[k] === "string") return obj[k].trim();
        var m = new RegExp('"' + k + '"\\s*:\\s*"((?:[^"\\\\]|\\\\.){1,160})').exec(src);
        return m ? m[1].replace(/\\(.)/g, "$1").trim() : "";
      }
      info.playbook = pick("playbook");
      info.label = pick("label");
      info.tier = pick("tier");
      if (/batch/i.test(info.tool) || /"agents"\s*:/.test(src)) {
        info.batch = true;
        var agents = obj && Array.isArray(obj.agents) ? obj.agents : null;
        info.count = agents ? Math.max(1, agents.length) : Math.max(1, (src.match(/"prompt"\s*:/g) || []).length);
        if (agents && agents[0] && typeof agents[0] === "object") {
          if (!info.playbook && typeof agents[0].playbook === "string") info.playbook = agents[0].playbook;
          if (!info.tier && typeof agents[0].tier === "string") info.tier = agents[0].tier;
        }
      }
      // A tool-summary preview is plain text (the label or playbook line).
      if (!obj && src && src.charAt(0) !== "{" && !info.label) info.label = src.slice(0, 80);
      return info;
    }
    function spawnInfoFromRow(row) {
      var det = row.parentNode;
      var pre = det && det.querySelector ? det.querySelector("pre.au-call-input") : null;
      var toolEl = row.querySelector(".au-tool"), pv = row.querySelector(".au-pv");
      var tool = toolEl ? (toolEl.getAttribute("title") || toolEl.textContent || "") : "";
      var text = pre ? pre.textContent : pv ? (pv.getAttribute("title") || pv.textContent || "") : "";
      var info = parseSpawnArgs(tool, text);
      info.call = row.getAttribute("data-call") || "";
      info.running = !!(row.classList && row.classList.contains("au-run"));
      info.failed = !!(row.classList && row.classList.contains("au-fail"));
      return info;
    }
    function indexDoHeads(root, headsById) {
      if (!root || !root.querySelectorAll) return;
      root.querySelectorAll(".au-do-head[data-do-group]").forEach(function (head) {
        var id = head.getAttribute("data-do-group");
        if (!id) return;
        var li = head.parentNode, list = li && li.parentNode;
        var byList = headsById.get(id);
        if (!byList) { byList = new Map(); headsById.set(id, byList); }
        if (list && !byList.has(list)) byList.set(list, head);
        if (!byList.has(null)) byList.set(null, head);
      });
    }
    function spawnEl(d, tag, cls, text, attrs) {
      var n = d.createElement(tag);
      n.className = cls;
      if (text != null) n.textContent = text;
      if (attrs) Object.keys(attrs).forEach(function (k) { if (attrs[k] != null) n.setAttribute(k, attrs[k]); });
      return n;
    }
    // ws/do tool names across harnesses: do, ws/do, ws.do, ws_do, Claude's
    // mcp__<srv>__do, and Gemini's single-underscore mcp_<srv>_do.
    function isDoToolName(name) {
      return /^(?:mcp__[a-z0-9_-]+__|mcp_[a-z0-9_-]+_|ws[/._]|wsflow[/._])?do$/.test(String(name || "").trim().toLowerCase());
    }
    var SPAWN_CALL_RE = /\bagent[._]spawn(?:_playbook|_batch)?\s*\(/g;
    // A flat (ungrouped) ws/do call row carries either raw input JSON with
    // the script in "code", or only its one-line tool summary. Script calls
    // are counted exactly; a summary that mentions spawning infers one.
    function flatDoSpawnInfo(row) {
      var det = row.parentNode;
      var pre = det && det.querySelector ? det.querySelector("pre.au-call-input") : null;
      var pv = row.querySelector(".au-pv");
      var src = String(pre ? pre.textContent : pv ? (pv.getAttribute("title") || pv.textContent || "") : "").trim();
      var info = { tool: "ws/do", playbook: "", label: "", tier: "", count: 0, batch: false, inferred: false };
      var exact = spawnCountAttr([row, det, det && det.parentNode]);
      var code = "";
      if (src.charAt(0) === "{") {
        try {
          var obj = JSON.parse(src);
          code = obj && typeof obj.code === "string" ? obj.code : "";
        } catch (e) {
          var m = /"code"\s*:\s*"((?:[^"\\]|\\.)*)/.exec(src);
          code = m ? m[1].replace(/\\n/g, "\n").replace(/\\(.)/g, "$1") : "";
        }
      }
      // A hydrated data-spawn-count is authoritative: 0 means no spawn.
      if (exact === 0) return null;
      if (code) {
        var calls = code.match(SPAWN_CALL_RE) || [];
        if (!calls.length && exact < 0) return null;
        info.count = calls.length;
        info.batch = calls.some(function (c) { return /_batch/.test(c); });
        var pick = function (k) {
          var r = new RegExp("\\b" + k + "\\s*:\\s*[\"'`]([^\"'`\\n]{1,80})[\"'`]").exec(code);
          return r ? r[1].trim() : "";
        };
        info.playbook = pick("playbook");
        info.label = pick("label");
        info.tier = pick("tier");
      } else if (/\bagent[._]spawn|\bspawn(?:s|ed|ing)?\b|\bsub-?agents?\b/i.test(src)) {
        info.count = 1;
        info.inferred = true;
      } else if (exact < 0) {
        return null;
      }
      if (exact > 0) {
        info.count = exact;
        info.inferred = false;
      }
      info.call = row.getAttribute("data-call") || "";
      info.running = !!(row.classList && row.classList.contains("au-run"));
      info.failed = !!(row.classList && row.classList.contains("au-fail"));
      return info;
    }
    // First positive-or-zero data-spawn-count on els (hydrated by the
    // backend later); -1 when none carries one.
    function spawnCountAttr(els) {
      for (var i = 0; i < els.length; i++) {
        var e = els[i];
        var v = e && e.getAttribute ? e.getAttribute("data-spawn-count") : null;
        var n = v == null || v === "" ? NaN : parseInt(v, 10);
        if (isFinite(n) && n >= 0) return n;
      }
      return -1;
    }

    var ROBOT_ICON = '<svg class="i" aria-hidden="true"><use href="#i-agents"></use></svg>';
    // One gutter robot per spawning row; the cluster title names the count
    // and who.
    function robotCluster(d, total, infos, inferred) {
      var who = [];
      infos.forEach(function (i) {
        var w = i.playbook || i.label;
        if (w && who.indexOf(w) < 0 && who.length < 3) who.push(w);
      });
      var label = inferred
        ? "Subagent spawn (count from the call summary)"
        : total + " subagent spawn" + (total === 1 ? "" : "s");
      if (who.length) label += ": " + who.join(", ");
      var wrap = spawnEl(d, "span", "d-wsdp-robots", null, { role: "img", title: label, "aria-label": label, "data-wsdp-count": String(total) });
      // One bare gutter icon; two or more agents add a session-rail-style
      // bottom-right count subscript.
      var bot = spawnEl(d, "span", "d-wsdp-robot", null, { "aria-hidden": "true" });
      bot.innerHTML = ROBOT_ICON;
      if (total >= 2) bot.appendChild(spawnEl(d, "span", "d-wsdp-robot-sub", String(total), { "aria-hidden": "true" }));
      wrap.appendChild(bot);
      return wrap;
    }
    function decorateSpawnGroup(head, infos, owner) {
      var d = head.ownerDocument, li = owner || head.parentNode;
      if (!d || !li) return;
      var exact = spawnCountAttr([li, head, head.parentNode]);
      var total = exact > 0 ? exact : infos.reduce(function (n, i) { return n + i.count; }, 0);
      var inferred = exact <= 0 && infos.every(function (i) { return i.inferred; });
      var sig = total + "#" + infos.map(function (i) {
        return [i.call, i.playbook, i.label, i.tier, i.count, i.running ? 1 : 0, i.failed ? 1 : 0, i.inferred ? 1 : 0].join("|");
      }).join(";");
      var chips = head.querySelector(".d-wsdp-chips");
      if (li.getAttribute("data-wsdp-sig") === sig && chips) return;
      li.setAttribute("data-wsdp-spawn", String(total));
      li.setAttribute("data-wsdp-sig", sig);
      var content = head.querySelector(".row-content"), tool = head.querySelector(".au-tool");
      if (!chips && content) {
        chips = spawnEl(d, "span", "d-wsdp-chips");
        if (tool && tool.nextSibling) content.insertBefore(chips, tool.nextSibling);
        else content.appendChild(chips);
      }
      // The robot hangs in the far-left gutter as a direct child of the
      // head (absolutely positioned; see dashboard-conv-motion.css).
      var oldBots = head.querySelectorAll ? head.querySelectorAll(".d-wsdp-robots") : [];
      for (var ob = 0; ob < oldBots.length; ob++) if (oldBots[ob].parentNode) oldBots[ob].parentNode.removeChild(oldBots[ob]);
      head.insertBefore(robotCluster(d, total, infos, inferred), head.firstChild || null);
      // Only the playbook names its spawns on the row.
      if (chips) {
        chips.textContent = "";
        infos.slice(0, 3).forEach(function (i) {
          if (i.playbook) chips.appendChild(spawnEl(d, "span", "d-wsdp-chip", i.playbook, { "data-wsdp-kind": "playbook", title: "playbook" }));
        });
      }
    }
    function decorateSpawnRow(row, info) {
      if (row.getAttribute("data-wsdp-spawn-row") && row.querySelector(".d-wsdp-rowchip")) return;
      var d = row.ownerDocument, content = row.querySelector(".row-content"), tool = row.querySelector(".au-tool");
      if (!d || !content) return;
      row.setAttribute("data-wsdp-spawn-row", info.batch ? "batch" : "1");
      var text = [info.playbook || info.label, info.tier, info.batch ? "\u00d7" + info.count : ""].filter(Boolean).join(" \u00b7 ");
      if (!text) return;
      var chip = spawnEl(d, "span", "d-wsdp-rowchip", text);
      if (tool && tool.nextSibling) content.insertBefore(chip, tool.nextSibling);
      else content.appendChild(chip);
    }
    var spawnSeen = new Set();
    // Decorates every spawning ws/do group or flat ws/do row under roots and
    // returns how many it decorated. Fresh arrivals of unseen spawn calls
    // fire one effect per group/row (at most two per sync).
    function scanSpawns(roots, fresh, eng) {
      var listRoots = Array.isArray(roots) ? roots : [];
      var headsById = new Map(), groups = new Map(), seenRows = new Set(), burst = [];
      var convoHeads = null;
      listRoots.forEach(function (root) { indexDoHeads(root, headsById); });
      listRoots.forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll('.au-do-child[data-do-id] summary.au-row[data-sumi="spawn"]').forEach(function (row) {
          if (seenRows.has(row)) return;
          seenRows.add(row);
          var child = row.closest ? row.closest(".au-do-child") : null;
          if (!child) return;
          var id = child.getAttribute("data-do-id"), list = child.parentNode;
          if (!id) return;
          var byList = headsById.get(id);
          var head = byList ? (byList.get(list) || byList.get(null) || null) : null;
          if (!head && typeof document !== "undefined" && document && typeof document.getElementById === "function") {
            if (!convoHeads) {
              convoHeads = new Map();
              indexDoHeads(document.getElementById("convo"), convoHeads);
            }
            var cByList = convoHeads.get(id);
            head = cByList ? (cByList.get(list) || cByList.get(null) || null) : null;
          }
          if (!head) return;
          var rows = groups.get(head);
          if (!rows) { rows = []; groups.set(head, rows); }
          rows.push(row);
        });
      });
      groups.forEach(function (rows, head) {
        var infos = [], fresh0 = 0;
        rows.forEach(function (row) {
          var info = spawnInfoFromRow(row);
          infos.push(info);
          decorateSpawnRow(row, info);
          if (info.call && !spawnSeen.has(info.call)) {
            spawnSeen.add(info.call);
            fresh0 += info.count;
          }
        });
        if (!infos.length) return;
        decorateSpawnGroup(head, infos);
        if (fresh && fresh0) burst.push({ li: head.parentNode, count: fresh0 });
      });
      // Flat ws/do rows (no .au-do-group; e.g. Gemini mcp_ws_do) decorate
      // their own li and summary row.
      var flats = new Set(), flatCount = 0;
      listRoots.forEach(function (root) {
        if (!root || !root.querySelectorAll) return;
        root.querySelectorAll("summary.au-row[data-call]").forEach(function (row) {
          var det = row.parentNode, li = det && det.parentNode, list = li && li.parentNode;
          if (!det || !det.classList || !det.classList.contains("au-call-details")) return;
          if (!li || li.tagName !== "LI" || li.hasAttribute("data-do-id")) return;
          if (!list || !list.classList || !list.classList.contains("au-calls")) return;
          var toolEl = row.querySelector(".au-tool");
          if (!toolEl || !isDoToolName(toolEl.getAttribute("title") || toolEl.textContent)) return;
          if (flats.has(row)) return;
          flats.add(row);
          var call = row.getAttribute("data-call") || "";
          var running = !!(row.classList && row.classList.contains("au-run"));
          var exact = spawnCountAttr([row, det, li]);
          var doneState = row.classList && row.classList.contains("au-fail") ? "fail" : "done";
          if (!running && exact !== 0 &&
              li.getAttribute("data-wsdp-sig") &&
              li.getAttribute("data-wsdp-sc") === String(exact) &&
              li.getAttribute("data-wsdp-done") === doneState &&
              row.querySelector(".d-wsdp-chips") &&
              (!fresh || !call || spawnSeen.has(call))) {
            flatCount++;
            return;
          }
          var info = flatDoSpawnInfo(row);
          if (!info) return;
          flatCount++;
          li.setAttribute("data-wsdp-flat", "1");
          li.setAttribute("data-wsdp-sc", String(exact));
          if (!info.running) li.setAttribute("data-wsdp-done", info.failed ? "fail" : "done");
          else li.removeAttribute("data-wsdp-done");
          decorateSpawnGroup(row, [info], li);
          if (info.call && !spawnSeen.has(info.call)) {
            spawnSeen.add(info.call);
            if (fresh) burst.push({ li: li, count: info.count });
          }
        });
      });
      if (spawnSeen.size > 2048) {
        var drop = 512;
        spawnSeen.forEach(function (k) { if (drop-- > 0) spawnSeen.delete(k); });
      }
      if (eng && fresh) burst.slice(-2).forEach(function (b) { eng.spawnFX(b.li, { count: b.count }); });
      return groups.size + flatCount;
    }
    var subLast = { tree: -1, convlive: -1 };
    function readSubCount(name) {
      if (typeof document === "undefined" || !document || typeof document.querySelector !== "function") return -1;
      var el = document.querySelector(name === "tree" ? "#r-tree .ag-source[data-sub]" : "#r-convlive .clive[data-sub]");
      var n = el ? parseInt(el.getAttribute("data-sub"), 10) : NaN;
      return isFinite(n) ? n : -1;
    }
    function latestLiveSpawnGroup() {
      var live = typeof document !== "undefined" ? document.getElementById("r-convlive") : null;
      var g = live ? live.querySelectorAll("li[data-wsdp-spawn]") : [];
      return g.length ? g[g.length - 1] : null;
    }
    // Region hook: entries/convlive scan spawn rows; tree/convlive watch the
    // direct-subagent count for upward deltas. No name seeds silently.
    function syncSpawns(eng, name, rows, fresh) {
      var d = typeof document !== "undefined" ? document : null;
      if (!d) return;
      if (!name) {
        scanSpawns([d.getElementById("convo"), d.getElementById("r-convlive")], false, null);
        subLast.tree = readSubCount("tree");
        subLast.convlive = readSubCount("convlive");
        return;
      }
      if (name === "entries") scanSpawns(rows || [], fresh, eng);
      if (name === "convlive") scanSpawns([d.getElementById("r-convlive")], fresh, eng);
      if (name !== "tree" && name !== "convlive") return;
      var n = readSubCount(name), prev = subLast[name];
      subLast[name] = n;
      if (!eng || !fresh || prev < 0 || n <= prev) return;
      var last = eng.lastSpawnFxAt();
      if (last && Date.now() - last < 1600) return;
      eng.spawnFX(latestLiveSpawnGroup(), { count: n - prev });
    }
    // Session reset / conversation switch: forget seen spawns and drop
    // in-flight spawn butterflies and WAAPI pulses.
    function resetSpawns() {
      spawnSeen.clear();
      subLast.tree = -1;
      subLast.convlive = -1;
      if (singleton) singleton.cancelSpawnFx();
    }

    var singleton = null;
    function mount(opts) {
      if (singleton) singleton.destroy();
      singleton = createEngine(opts);
      singleton.syncFromDOM();
      return singleton;
    }
    function unmount() {
      if (singleton) singleton.destroy();
      singleton = null;
    }
    function getInstance() { return singleton; }

    // Public names: the adapter API plus the engine's pure helpers,
    // re-exported from the WsConvMotionCore bridge when it is loaded.
    var api = {
      classifyTool: classifyTool,
      createEngine: createEngine,
      mount: mount,
      unmount: unmount,
      getInstance: getInstance,
      parseSpawnArgs: parseSpawnArgs,
      isDoToolName: isDoToolName,
      scanSpawns: scanSpawns,
      syncSpawns: syncSpawns,
      resetSpawns: resetSpawns
    };
    if (Core) [
      "MOTION_REGISTRY", "PALETTES", "evalHermite2D", "SPAWN_MOTIONS", "shuffleMotionBag", "BUTTERFLY_DUR",
      "butterflyTime", "butterflyFlight", "butterflyGap", "flutterPoint", "butterflyPath", "butterflyPoint",
      "butterflyBeat", "butterflyWingFlap", "BFLY_FORE", "BFLY_HIND"
    ].forEach(function (k) { api[k] = Core[k]; });
    return api;
  })();

  if (typeof window !== "undefined") window.WsConvMotion = WsConvMotion;

  var convMotionEngine = null, convMotionSuspended = false;
  if (typeof onSessionReset === "function") onSessionReset(function () {
    convMotionSuspended = true;
    WsConvMotion.unmount();
    WsConvMotion.resetSpawns();
    convMotionEngine = null;
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    // Boot runs while swapping is still true, after incoming regions are bound.
    convMotionSuspended = false;
    convMotionSync();
  });
  function convMotionInit() {
    // Late syncs during fragment fetch must not remount the outgoing DOM.
    if (convMotionSuspended) return null;
    if (convMotionEngine) return convMotionEngine;
    if (typeof doc === "undefined" || !doc || !doc.getElementById("convo")) return null;
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionInit") : null;
    try {
      convMotionEngine = WsConvMotion.mount({});
      return convMotionEngine;
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function convMotionSync(name, rows) {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionSync") : null;
    try {
      var eng = convMotionInit();
      var fresh = !(typeof swapping !== "undefined" && swapping);
      if (eng) {
        if (name !== "tree") eng.syncFromDOM();
        if (name === "entries") eng.syncEntries(rows || [], fresh);
        if (name === "convlive") eng.syncEntries([doc.getElementById("r-convlive")], fresh);
      }
      // Spawn decoration does not depend on the engine; only the FX does.
      if (!convMotionSuspended) WsConvMotion.syncSpawns(eng, name, rows, fresh);
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  function convMotionRelayout() {
    var jTok = typeof WsJank !== "undefined" && WsJank ? WsJank.begin("convMotion", "convMotionRelayout") : null;
    try {
      if (convMotionEngine) convMotionEngine.relayout();
    } finally {
      if (jTok) WsJank.end(jTok);
    }
  }
  if (typeof doc !== "undefined" && doc && doc.getElementById && doc.getElementById("convo")) {
    convMotionInit();
  }
