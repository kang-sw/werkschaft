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
  // Motion mounts before the stream opens. Keep the drop time across
  // remounts, including when the socket closes between sessions.
  var convMotionDisconnectedAt = Date.now();
  function convMotionStreamSync(on) {
    convMotionDisconnectedAt = on ? null : Date.now();
    WsConvMotion.getInstance()?.syncStream();
  }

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
      var hostedActivity = false;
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

      function syncStale(now, active, changed) {
        // The hosted snapshot may be minutes old even on a healthy turn.
        // Only time without a stream counts against its fallback window.
        var since = hostedActivity ? convMotionDisconnectedAt : (lastActivityAt > 0 ? lastActivityAt : now);
        if (since === null) {
          clearStaleTimer();
          stale = false;
          return;
        }
        var remaining = staleMs - Math.max(0, now - since);
        if (remaining <= 0) {
          clearStaleTimer();
          if (!stale) {
            stale = true;
            stopAllMotion();
          }
          return;
        }
        if (changed) stale = false;
        if (!active) { clearStaleTimer(); return; }
        if (stale || (!changed && staleTimer)) return;
        clearStaleTimer();
        var timer = staleTimer = setTimeout(function () {
          if (staleTimer !== timer) return;
          staleTimer = 0;
          if (runnerMode === "idle" || (hostedActivity && convMotionDisconnectedAt === null)) return;
          stale = true;
          stopAllMotion();
          postGates();
          syncActivityDOM();
        }, remaining);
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

