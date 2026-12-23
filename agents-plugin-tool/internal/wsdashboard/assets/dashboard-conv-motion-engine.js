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

