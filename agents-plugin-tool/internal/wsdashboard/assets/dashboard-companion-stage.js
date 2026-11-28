(function (C) {
  "use strict";
  const { clamp, mix } = C;
  const landmarks = ["composer-top", "whiteboard-ask", "hud-roster"];
  const RAIL_MIN_WIDTH = 1600;
  const VRM_BREAKOUT_FPS = 60;
  const VRM_ACTIVE_FPS = 30;
  const VRM_IDLE_FPS = 6;
  const VRM_IDLE_AFTER_MS = 5000;
  const VRM_SPLITTER_TRIM_PX = 4;
  const railRowSelector = ".rs[data-rid]";
  let mountedRailObserver, mountedStage = null;

  // phoneSnapNewer reports whether companion phone snapshot next may replace
  // prev: a different daemon epoch (a restarted daemon restarts seq) or a seq
  // no older than prev's. Snapshots without seq are accepted.
  function phoneSnapNewer(prev, next) {
    if (!prev || !next) return !!next;
    if ((prev.epoch || 0) !== (next.epoch || 0)) return true;
    const a = Number(prev.seq), b = Number(next.seq);
    if (!Number.isFinite(a) || !Number.isFinite(b)) return true;
    return b >= a;
  }

  function railSignals() {
    let rows = new Map();

    function read(fragment, activeRid, baseline) {
      const nodes = fragment.querySelectorAll(railRowSelector), next = new Map();
      const childApprovals = new Set();
      for (const row of nodes) {
        if (!row.matches(".ended, .stopped") && row.hasAttribute("data-ap")) {
          const parent = row.closest(".rkids")?.dataset.parent;
          if (parent) childApprovals.add(parent);
        }
      }
      let winner = null;
      function offer(id, kind, priority, order, token) {
        const active = id === activeRid;
        const rank = priority * 4 + (active ? 2 : 0) + order;
        if (!winner || rank > winner.rank) winner = { rid: id, kind, token, rank, source: "rail" };
      }
      for (const row of nodes) {
        const id = row.dataset.rid;
        if (!id || next.has(id) || row.matches(".ended, .stopped")) continue;
        const previous = rows.get(id), busy = row.dataset.busy === "1", top = !row.hasAttribute("data-g");
        const working = row.dataset.active === "1";
        // Match rail notices: keep the session's own work marked until its busy span ends.
        const active = busy && (working || !!(previous?.busy && previous.active));
        const approval = row.hasAttribute("data-ap") || top && !childApprovals.has(id) && !!row.querySelector(".kap");
        const failure = !!row.querySelector(".hb.err");
        const asks = row.dataset.asks === undefined ? null : new Set(row.dataset.asks.trim().split(/\s+/).filter(Boolean));
        next.set(id, { busy, active, working, top, approval, failure, asks });
        if (baseline) continue;
        if (failure && !previous?.failure) offer(id, "session.error", 70, 0);
        if (approval && !previous?.approval) offer(id, "ask.open", 65, 1, "perm:" + id);
        if (asks && previous?.asks) {
          for (const ask of asks) {
            if (!previous.asks.has(ask)) offer(id, "ask.open", 65, 0, "ask:" + id + ":" + ask);
          }
        }
        if (id !== activeRid && top && previous?.top && previous.busy && previous.active && !busy && !approval && !failure) {
          offer(id, "global.session_done", 52, 0);
        }
      }
      rows = next;
      return winner;
    }

    function posture(activeRid, activity) {
      let permission = "", failure = "", working = 0;
      for (const [id, row] of rows) {
        if (row.approval && (!permission || id === activeRid)) permission = id;
        if (row.failure && (!failure || id === activeRid)) failure = id;
        if (id !== activeRid && row.working && !row.approval && !row.failure) working++;
      }
      if (activity === "permission") return { activity, rid: activeRid };
      if (permission) return { activity: "permission", rid: permission };
      if (activity === "error") return { activity, rid: activeRid };
      if (failure) return { activity: "error", rid: failure };
      if (activity === "idle" && working) return { activity: "tool", rid: "" };
      return { activity, rid: "" };
    }
    return { read, posture };
  }

  function signalPairs() {
    const pending = new Map();
    return {
      observe(signal, stamp) {
        if (!/^(?:ask|perm):/.test(signal.token || "")) return false;
        for (const [key, prior] of pending) if (stamp - prior.stamp > 1250) pending.delete(key);
        const prior = pending.get(signal.token);
        if (prior && prior.source !== signal.source) {
          pending.delete(signal.token);
          return true;
        }
        pending.set(signal.token, { source: signal.source, stamp });
        return false;
      },
      clear() { pending.clear(); }
    };
  }

  function resizeControl(grip, options, currentSize, changed, limits = {}) {
    const key = limits.key || "ws.companion.vrmHeight";
    const minSize = limits.min ?? 152;
    const maxSize = limits.max ?? 360;
    const isActive = limits.active || (() => true);
    const invertX = !!limits.invertX;
    const verticalOnly = !!limits.verticalOnly;
    let preferred = null, active = null, cap = maxSize;
    try {
      const saved = window.localStorage.getItem(key);
      const value = Number(saved);
      if (saved !== null && Number.isFinite(value) && value >= minSize && value <= maxSize) preferred = value;
    } catch (_) { /* Storage may be unavailable. */ }
    function persist() {
      try { window.localStorage.setItem(key, String(preferred)); } catch (_) { /* Storage may be unavailable. */ }
    }
    function update(value) {
      preferred = Math.round(clamp(value, Math.min(minSize, cap), cap));
      changed();
    }
    grip.addEventListener("pointerdown", event => {
      if (!isActive() || event.button !== 0 || active) return;
      event.preventDefault();
      active = { id: event.pointerId, x: event.clientX, y: event.clientY, size: currentSize() };
      grip.setPointerCapture(event.pointerId);
    }, options);
    grip.addEventListener("pointermove", event => {
      if (active?.id !== event.pointerId) return;
      const dx = invertX ? active.x - event.clientX : event.clientX - active.x;
      const dy = active.y - event.clientY;
      update(active.size + (verticalOnly ? dy : (Math.abs(dx) >= Math.abs(dy) ? dx : dy)));
    }, options);
    function finish(event) {
      if (active?.id !== event.pointerId) return;
      active = null;
      if (preferred !== null) persist();
    }
    for (const name of ["pointerup", "pointercancel", "lostpointercapture"]) grip.addEventListener(name, finish, options);
    grip.addEventListener("keydown", event => {
      if (!isActive()) return;
      const direction = { ArrowRight: 1, ArrowUp: 1, ArrowLeft: -1, ArrowDown: -1 }[event.key];
      if (!direction) return;
      event.preventDefault();
      update(currentSize() + direction * 4);
      persist();
    }, options);
    return {
      isActive() { return !!active; },
      hasPreferred() { return preferred !== null; },
      value(fallback, width, height) {
        cap = Math.max(1, Math.min(maxSize, width - 24, height - 24));
        const value = Math.min(preferred ?? fallback, cap);
        grip.setAttribute("aria-valuemin", String(Math.min(minSize, cap)));
        grip.setAttribute("aria-valuemax", String(cap));
        grip.setAttribute("aria-valuenow", String(Math.round(value)));
        return value;
      },
      reset() {
        preferred = null;
        try { window.localStorage.removeItem(key); } catch (_) { /* Storage may be unavailable. */ }
        changed();
      }
    };
  }

  function gearIcon(doc) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = doc.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    const teeth = doc.createElementNS(ns, "circle");
    for (const [name, value] of [["cx", "12"], ["cy", "12"], ["r", "8"], ["fill", "none"], ["stroke", "currentColor"],
      ["stroke-width", "4"], ["stroke-dasharray", "3.14 3.14"]]) teeth.setAttribute(name, value);
    const ring = doc.createElementNS(ns, "circle");
    for (const [name, value] of [["cx", "12"], ["cy", "12"], ["r", "5"], ["fill", "none"], ["stroke", "currentColor"],
      ["stroke-width", "2.5"]]) ring.setAttribute(name, value);
    svg.append(teeth, ring);
    return svg;
  }

  function chatIcon(doc) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = doc.createElementNS(ns, "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    const bubble = doc.createElementNS(ns, "path");
    bubble.setAttribute("d", "M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z");
    bubble.setAttribute("fill", "none");
    bubble.setAttribute("stroke", "currentColor");
    bubble.setAttribute("stroke-width", "2");
    bubble.setAttribute("stroke-linecap", "round");
    bubble.setAttribute("stroke-linejoin", "round");
    svg.append(bubble);
    for (const cx of ["9.2", "12.5", "15.8"]) {
      const dot = doc.createElementNS(ns, "circle");
      dot.setAttribute("cx", cx);
      dot.setAttribute("cy", "11.5");
      dot.setAttribute("r", "1.05");
      dot.setAttribute("fill", "currentColor");
      svg.append(dot);
    }
    return svg;
  }

  function tOr(key, fallback) {
    if (typeof window.wsT === "function") {
      const val = window.wsT(key);
      if (val && val !== key) return val;
    }
    return fallback;
  }

  function mount(config, mute, openSettings) {
    const doc = document, root = doc.documentElement, rail = doc.getElementById("rail");
    const cancel = new AbortController(), options = { signal: cancel.signal };
    const node = doc.createElement("div");
    node.className = "ws-companion";
    node.dataset.renderer = "none";
    node.dataset.dock = "hidden";
    const hit = doc.createElement("div");
    hit.className = "ws-companion-hit";
    const character = doc.createElement("button");
    character.type = "button";
    character.className = "ws-companion-character";
    character.title = wsT("js.companion.character");
    character.setAttribute("aria-label", character.title);
    character.setAttribute("aria-haspopup", "true");
    character.setAttribute("aria-expanded", "false");
    const stageOverlay = doc.createElement("div");
    stageOverlay.className = "ws-companion-stage-overlay";
    stageOverlay.setAttribute("aria-hidden", "true");
    stageOverlay.hidden = true;
    const vrmContainer = doc.createElement("div");
    vrmContainer.className = "ws-companion-vrm-wrap";
    vrmContainer.setAttribute("aria-hidden", "true");
    vrmContainer.hidden = true;
    stageOverlay.append(vrmContainer);
    const grip = doc.createElement("div");
    grip.className = "ws-companion-resize";
    grip.tabIndex = 0;
    grip.setAttribute("role", "slider");
    grip.setAttribute("aria-label", wsT("js.companion.resize"));
    grip.setAttribute("aria-valuemin", "152");
    const gear = doc.createElement("button");
    gear.type = "button";
    gear.className = "ws-companion-gear";
    gear.title = wsT("js.companion.settings");
    gear.setAttribute("aria-label", gear.title);
    gear.append(gearIcon(doc));
    if (openSettings) {
      gear.addEventListener("click", () => {
        controls.close();
        openSettings(gear);
      }, options);
    } else {
      gear.hidden = true;
    }
    const chatBtn = doc.createElement("button");
    chatBtn.type = "button";
    chatBtn.id = "companion-chat-btn";
    chatBtn.className = "ws-companion-chat-btn";
    chatBtn.title = tOr("js.companion.messenger.open", "Open companion messenger");
    chatBtn.setAttribute("aria-label", chatBtn.title);
    chatBtn.setAttribute("aria-expanded", "false");
    chatBtn.setAttribute("aria-pressed", "false");
    chatBtn.setAttribute("aria-controls", "companion-messenger");
    chatBtn.append(chatIcon(doc));
    const unreadBadge = doc.createElement("span");
    unreadBadge.className = "ws-companion-unread";
    unreadBadge.hidden = true;
    unreadBadge.setAttribute("aria-live", "polite");
    chatBtn.append(unreadBadge);
    chatBtn.addEventListener("click", event => {
      event.stopPropagation();
      controls.close();
      window.WsCompanionMessenger?.toggle?.(chatBtn);
    }, options);
    const laptopHit = doc.createElement("button");
    laptopHit.type = "button";
    laptopHit.className = "ws-companion-laptop-hit";
    laptopHit.title = tOr("js.companion.messenger.open", "Open companion messenger");
    laptopHit.setAttribute("aria-label", laptopHit.title);
    laptopHit.setAttribute("aria-expanded", "false");
    laptopHit.setAttribute("aria-pressed", "false");
    laptopHit.setAttribute("aria-controls", "companion-messenger");
    laptopHit.hidden = true;
    laptopHit.addEventListener("click", event => {
      event.stopPropagation();
      controls.close();
      markVrmActivity();
      window.WsCompanionMessenger?.toggle?.(laptopHit);
      schedule();
    }, options);
    const knockFxLayer = doc.createElement("div");
    knockFxLayer.className = "ws-companion-knock-fx";
    knockFxLayer.setAttribute("aria-hidden", "true");
    hit.append(character, laptopHit, knockFxLayer, grip, chatBtn, gear);
    hit.hidden = true;
    const menu = doc.createElement("div");
    menu.className = "ws-companion-menu";
    menu.setAttribute("aria-label", character.title);
    menu.hidden = true;
    node.append(stageOverlay, hit, menu);
    doc.body.append(node);

    let model = null, rig = null, view = null, runner = C.scenarioRunner(), timing = C.timing();
    let state = window.WsShell.companionContext();
    let activeRid = root.dataset.rid || "", posture = { activity: "idle", rid: "" }, switchedAt = -Infinity;
    let markedRid, railMark;
    const railEvents = railSignals(), pairs = signalPairs();
    let currentConfig = config;
    let frame = 0, idleTimer = 0, last = 0, now = 0, viewStart = 0, lastBusy = 0, nextIdle = 45000;
    let lastVrmRenderAt = -Infinity, lastVrmActivityAt = 0, vrmIdleMode = false, vrmBreakoutActive = false, vrmTargetFps = VRM_ACTIVE_FPS, lastVrmGazeX = 0, lastVrmGazeY = 0;
    let vrmRailVisible = false, cursorSeen = false, lastVrmW = 0, lastVrmH = 0, lastVrmDpr = 0;
    let lastVrmVw = 0, lastVrmVh = 0, lastVrmAnchorLeft = NaN, lastVrmAnchorTop = NaN;
    let beat = null, viewBeat = null, viewPlaying = null, fx = null, decoration = null, fxWidth = 36, fxHeight = 24, lastCount = null;
    const quipCtrl = C.quip?.create?.(node, doc) || null;
    let lastQuipPlaying = null, lastQuipText = "", wasVrmSpeaking = false;
    let size = 96, vrmHeight = 240, dpr = 1, vw = 0, vh = 0, dirty = true;
    let frameElement = null, frameInput = null, frameBox = null;
    let home = { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false };
    let vrmPointer = null, lastVrmPointer = null, hitArea = "";
    let companionHover = false;
    let lastLaptopHitBox = null;
    const lastLaptopHitStyle = { hidden: true, left: "", top: "", width: "", height: "", source: "" };
    let latestPhoneSnap = null;
    let latestMood = null;
    // Phone gesture received while no rig was mounted; replayed after the
    // latest phone snapshot once a rig mounts unless a newer snapshot came.
    let pendingPhoneGesture = "";
    const wideMq = typeof window.matchMedia === "function" ? window.matchMedia("(min-width: 1600px)") : null;
    const position = { x: 0, y: 0 }, cursor = { x: 0, y: 0 }, gaze = { x: 0, y: 0 };
    const bodyBox = {};
    const guards = { routeKind: "home", pose: "stand", idleMs: 0 };
    let marks = Object.create(null);

    function isVrm() { return rig?.renderer === "vrm"; }
    function markVrmActivity() {
      lastVrmActivityAt = performance.now();
      if (vrmIdleMode) {
        vrmIdleMode = false;
        if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
      }
    }

    // The focus report carries the session this stage shows and the pack it
    // renders; when no VRM pack is active, empty pack is reported.
    function reportFocus() { C.focus?.show(activeRid, model?.id || ""); }
    function notice(key) { window.WsToast?.show(wsT("js.companion." + key), { kind: "notice" }); }

    function clearStage() {
      abortVrmBreakout("pack-cleared");
      if (rig && typeof rig.dispose === "function") rig.dispose();
      rig = null;
      model = null;
      view = null;
      beat = null;
      viewBeat = null;
      viewPlaying = null;
      fx = null;
      lastCount = null;
      vrmRailVisible = false;
      vrmIdleMode = false;
      vrmBreakoutActive = false;
      vrmPointer = null;
      lastVrmPointer = null;
      lastVrmW = 0;
      lastVrmH = 0;
      lastVrmDpr = 0;
      lastVrmVw = 0;
      lastVrmVh = 0;
      lastVrmAnchorLeft = NaN;
      lastVrmAnchorTop = NaN;
      clearRailDock();
      setHitArea("");
      node.dataset.pack = "";
      node.dataset.rev = "";
      node.dataset.renderer = "none";
      node.dataset.dock = "hidden";
      node.dataset.avoiding = "0";
      node.removeAttribute("data-render-mode");
      stageOverlay.hidden = true;
      vrmContainer.hidden = true;
      hit.hidden = true;
      syncLaptopHit();
      controls.close();
      if (decoration) decoration.hidden = true;
      quipCtrl?.hide?.();
      lastQuipPlaying = null;
      lastQuipText = "";
      if (frame) { cancelAnimationFrame(frame); frame = 0; }
      if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
      last = 0;
      lastVrmRenderAt = -Infinity;
      home = { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false };
      reportFocus();
    }

    const loader = C.packLoader(pack => {
      if (!pack || pack.renderer !== "vrm") {
        clearStage();
        return;
      }
      const makeAdapter = C.makeVrmAdapter || C.makeVrmRig;
      if (typeof makeAdapter !== "function") {
        clearStage();
        return;
      }
      const next = makeAdapter(pack, {
        onReady: () => {
          if (!vrmRailVisible) { next.pause?.(); return; }
          syncLaptopHit(next.getLaptopBounds?.());
          markVrmActivity();
          invalidated();
        },
        onLaptopBoundsChange: bounds => {
          if (rig === next) syncLaptopHit(bounds);
        },
        onRenderModeChange: mode => {
          if (rig === next) {
            node.dataset.renderMode = mode || "docked";
            measureCharacter();
            syncLaptopHit();
          }
        },
        onContextLost: () => {
          cancelAnimationFrame(frame);
          if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
          frame = 0;
          last = 0;
          lastVrmRenderAt = -Infinity;
        },
        onContextRestored: () => {
          if (!vrmRailVisible) { next.pause?.(); return; }
          markVrmActivity();
          invalidated();
        },
        onSpeechStart: () => {
          if (rig === next && vrmRailVisible && !doc.hidden) {
            markVrmActivity();
            schedule();
          }
        },
        onSpeechStop: () => {
          if (rig === next && vrmRailVisible && !doc.hidden) {
            schedule();
          }
        }
      });
      next.view("stand", null, "idle", []);
      const prevRig = rig;
      if (prevRig && prevRig !== next && typeof prevRig.dispose === "function") prevRig.dispose();
      model = pack;
      rig = next;
      replayPhoneToRig();
      runner = C.scenarioRunner(pack.manifest.scenarios);
      timing = C.timing(pack.manifest);
      if (now - switchedAt < 900) runner.fire("route.switch", switchedAt, guards);
      viewBeat = null;
      dirty = true;
      node.dataset.pack = pack.id;
      node.dataset.rev = pack.rev;
      node.dataset.renderer = "vrm";
      vrmContainer.hidden = false;
      vrmRailVisible = false;
      lastVrmW = 0;
      lastVrmH = 0;
      lastVrmDpr = 0;
      lastVrmVw = 0;
      lastVrmVh = 0;
      lastVrmAnchorLeft = NaN;
      lastVrmAnchorTop = NaN;
      clearRailDock();
      layout();
      const slotEl = rail?.querySelector("#rail-companion-slot");
      const sr = slotEl && !slotEl.hidden ? slotEl.getBoundingClientRect() : null;
      const anchorW = Math.max(160, Math.round(sr && sr.width > 0 ? sr.width : size));
      const anchorH = Math.max(140, Math.round(sr && sr.height > 0 ? sr.height : vrmHeight));
      const anchorL = sr && Number.isFinite(sr.left) && sr.width > 0 ? sr.left : Math.max(0, home.x - anchorW / 2);
      const anchorT = sr && Number.isFinite(sr.top) && sr.height > 0 ? sr.top : Math.max(0, home.y - anchorH);
      const nextDpr = Math.min(dpr, 2);
      next.mount?.(vrmContainer, {
        width: anchorW,
        height: anchorH,
        dpr: nextDpr,
        viewport: { width: Math.max(64, Math.round(vw || window.innerWidth || anchorW)), height: Math.max(64, Math.round(vh || window.innerHeight || anchorH)), dpr: nextDpr },
        anchorRect: { left: anchorL, top: anchorT, width: anchorW, height: anchorH }
      });
      if (vrmRailVisible) {
        markVrmActivity();
        stageOverlay.hidden = false;
        hit.hidden = false;
      } else {
        next.pause?.();
        stageOverlay.hidden = true;
        hit.hidden = true;
      }
      reportFocus();
      if (!menu.hidden) controls.rebuild();
      schedule();
    }, () => notice("pack_failed"));

    function placeMenu() {
      if (menu.hidden) return;
      controls.measure();
      const rightEdge = position.x + (bodyBox.width || size) / 2 + 6;
      const bottomEdge = (Number.isFinite(bodyBox.y) ? bodyBox.y : position.y - vrmHeight) + (bodyBox.height || vrmHeight);
      controls.place(rightEdge, bottomEdge, vw, vh);
    }

    const controls = C.quickMenu(node, character, menu, options, {
      returnHome, resetSize, mute, applyPreset: () => {}, notice, openSettings,
      extraTriggers: [laptopHit],
      onOpen() {
        placeMenu();
        if (isVrm() && vrmRailVisible) { markVrmActivity(); schedule(); }
      },
      presets: () => ({ available: [], preset: "" }),
      async reloadPack() {
        await loader.reload(cancel.signal);
        if (!cancel.signal.aborted) requestPack(true);
      }
    });

    function apply(next) {
      currentConfig = next;
      requestPack();
    }

    const knockTimers = new Set();

    function isModalDimActive() {
      return !!(root?.hasAttribute?.("data-fdim"));
    }

    function abortVrmBreakout(reason) {
      if (!isVrm()) return false;
      const was = !!rig?.abortBreakout?.(reason);
      vrmBreakoutActive = false;
      node.dataset.renderMode = "docked";
      if (vrmRailVisible && size > 0 && vrmHeight > 0) {
        bodyBox.width = Math.max(0, Math.round(size) - VRM_SPLITTER_TRIM_PX);
        bodyBox.height = vrmHeight;
        bodyBox.x = home.x - size / 2;
        bodyBox.y = home.y - vrmHeight;
        const wStr = bodyBox.width + "px", hStr = bodyBox.height + "px";
        const tStr = "translate3d(" + bodyBox.x + "px," + bodyBox.y + "px,0) rotate(0rad) scale(1,1)";
        if (wStr !== lastHitW) { hit.style.width = wStr; lastHitW = wStr; }
        if (hStr !== lastHitH) { hit.style.height = hStr; lastHitH = hStr; }
        if (tStr !== lastHitTransform) { hit.style.transform = tStr; lastHitTransform = tStr; }
      }
      syncLaptopHit();
      return was;
    }

    function setMood(mood) {
      if (!C.record(mood)) return null;
      latestMood = mood;
      return rig?.setMood?.(mood) ?? null;
    }

    function replayPhoneToRig() {
      if (!rig) return;
      if (latestMood) rig.setMood?.(latestMood);
      if (latestPhoneSnap && !C.reflex?.suppressPhoneSnapshot?.(latestPhoneSnap)) rig.setPhoneState?.(latestPhoneSnap);
      if (pendingPhoneGesture) {
        const g = pendingPhoneGesture;
        pendingPhoneGesture = "";
        rig.triggerGesture?.(g);
      }
    }

    function spawnKnockFx(clientX, clientY, label) {
      if (!knockFxLayer) return;
      const rect = typeof hit.getBoundingClientRect === "function" ? hit.getBoundingClientRect() : null;
      const relX = rect && Number.isFinite(clientX) && (clientX !== 0 || clientY !== 0)
        ? clamp(clientX - rect.left, 18, Math.max(18, (rect.width || size) - 18))
        : Math.round((rect?.width || size) * 0.5);
      const relY = rect && Number.isFinite(clientY) && (clientX !== 0 || clientY !== 0)
        ? clamp(clientY - rect.top, 22, Math.max(22, (rect.height || vrmHeight) - 22))
        : Math.round((rect?.height || vrmHeight) * 0.42);
      const r1 = doc.createElement("span");
      r1.className = "ws-knock-ring";
      r1.style.left = relX + "px";
      r1.style.top = relY + "px";
      const r2 = doc.createElement("span");
      r2.className = "ws-knock-ring ring-2";
      r2.style.left = relX + "px";
      r2.style.top = relY + "px";
      const word = doc.createElement("span");
      word.className = "ws-knock-word";
      word.textContent = label || tOr("js.companion.knock.cue", "톡톡");
      word.style.left = relX + "px";
      word.style.top = Math.max(18, relY - 8) + "px";
      knockFxLayer.append(r1, r2, word);
      const tid = setTimeout(() => {
        knockTimers.delete(tid);
        r1.remove?.();
        r2.remove?.();
        word.remove?.();
      }, 840);
      knockTimers.add(tid);
    }

    function updateUnreadBadge(count) {
      const n = Number.isFinite(count) ? Math.max(0, Math.floor(count)) : 0;
      unreadBadge.hidden = n <= 0;
      unreadBadge.textContent = n > 9 ? "9+" : (n > 0 ? String(n) : "");
      chatBtn.dataset.unread = n > 0 ? "1" : "0";
    }

    function phoneState(snap) {
      if (!C.record(snap)) return;
      // Monotonic seq guard: a late HTTP /thread or /mark-read answer carrying
      // an older phone_active snapshot never overwrites a newer putdown/idle.
      if (!phoneSnapNewer(latestPhoneSnap, snap)) return;
      latestPhoneSnap = snap;
      if (C.record(snap.mood)) latestMood = snap.mood;
      updateUnreadBadge(snap.unreadClient || 0);
      if (rig?.setPhoneState && !C.reflex?.suppressPhoneSnapshot?.(snap)) {
        rig.setPhoneState(snap);
      } else if (!rig && pendingPhoneGesture) {
        // A newer authoritative phone snapshot supersedes a phone gesture
        // buffered while no rig was mounted.
        pendingPhoneGesture = "";
      }
      if (isVrm() && vrmRailVisible && (snap.state === "phone_active" || (snap.unreadAgent || 0) > 0 || snap.phoneFaceDown)) {
        markVrmActivity();
        schedule();
      }
    }

    // command plays an agent-director command for the shown session over the
    // rules engine until its TTL ends. Wildcard "*" targets the active shell
    // companion regardless of focused session tab (used by phone/MCP tools).
    function command(payload) {
      if (!C.record(payload)) return false;
      if (payload.sessionId !== "*" && (!activeRid || payload.sessionId !== activeRid)) return false;
      if (C.reflex && C.reflex.onCommand(payload) === false) return false;
      const hasMood = C.record(payload.mood);
      if (hasMood) setMood(payload.mood);
      if (!rig) {
        // Buffer phone choreography until a rig mounts so pickup/putdown are
        // never dropped while the pack loads.
        if (typeof payload.gesture === "string" && payload.gesture.startsWith("phone_")) {
          pendingPhoneGesture = payload.gesture;
          return true;
        }
        return hasMood;
      }
      const directed = C.directedCommand(payload, model, runner);
      if (typeof payload.gesture === "string" && payload.gesture) {
        rig.triggerGesture?.(payload.gesture);
      }
      const breakoutMode = payload.breakout === "bleed" || payload.breakout === "roam" ? payload.breakout : "";
      let breakoutStarted = false;
      if (breakoutMode && vrmRailVisible && !doc.hidden && !isModalDimActive()) {
        rig.triggerBreakout?.(breakoutMode, {
          target: payload.breakout_target || payload.breakoutTarget || "",
          reason: "directed-" + breakoutMode,
          duration: Number.isFinite(payload.ttl_ms) && payload.ttl_ms > 0 ? payload.ttl_ms / 1000 : undefined
        });
        breakoutStarted = true;
      }
      if (!directed) {
        if ((typeof payload.gesture === "string" && payload.gesture) || breakoutStarted || hasMood) {
          markVrmActivity();
          schedule();
          return true;
        }
        return false;
      }
      runner.direct(directed.beats, now, directed.ttl, directed.id);
      viewBeat = null;
      markVrmActivity();
      schedule();
      return true;
    }

    function requestPack(force) {
      loader.load(currentConfig.pack || "", state, force);
    }

    function reset(id, switched) {
      activeRid = id || "";
      state = window.WsShell.companionContext(activeRid ? "session" : "home");
      marks = Object.create(null);
      runner.reset();
      pairs.clear();
      if (lastQuipText) {
        lastQuipPlaying = null;
        lastQuipText = "";
        quipCtrl?.hide?.();
        rig?.stopSpeech?.();
      }
      viewBeat = null;
      nextIdle = now + 45000;
      lastBusy = now;
      switchedAt = switched ? now : -Infinity;
      if (switched) {
        abortVrmBreakout("session-switch");
        fire("route.switch");
      }
      updatePosture();
      requestPack();
      invalidated();
      reportFocus();
    }

    function context(payload, frameRect) {
      const previous = state.activity;
      const previousComposer = marks["composer-top"];
      state = payload.activity === "streaming" ? { ...payload, activity: "replying" } : payload;
      frameBox = frameRect;
      marks = Object.create(null);
      for (const id of landmarks) {
        const m = payload.landmarks[id];
        if (!m || ![m.x, m.y, m.width, m.height].every(Number.isFinite) || m.width <= 0 || m.height <= 0) continue;
        const left = frameRect.left + m.x;
        const top = frameRect.top + m.y;
        marks[id] = { left, top, right: left + m.width, bottom: top + m.height, width: m.width, height: m.height, x: left + m.width / 2, y: top };
      }
      const composer = marks["composer-top"];
      if (composer?.left !== previousComposer?.left || composer?.y !== previousComposer?.y) {
        dirty = true;
      }
      requestPack();
      if (previous === "replying" && state.activity !== "replying") runner.endReply();
      updatePosture();
      for (const event of payload.events) {
        if (!event || typeof event.kind !== "string") continue;
        const token = typeof event.token === "string" ? event.token : "";
        const rid = token.startsWith("perm:") ? token.slice(5) : payload.sessionId;
        receiveSignal({ kind: event.kind, token, rid, source: "frame" });
      }
      if (payload.events.length || previous !== state.activity) markVrmActivity();
      schedule();
    }

    function updatePosture() {
      const next = railEvents.posture(activeRid, state.activity);
      if (next.activity !== posture.activity) { lastBusy = now; nextIdle = now + 45000; }
      posture = next;
    }

    function receiveSignal(signal) {
      if (pairs.observe(signal, performance.now())) {
        if (signal.source === "frame") runner.preferFrame(signal);
      } else fire(signal.kind, signal);
    }

    function observeRail(fragment, id, baseline) {
      activeRid = id || "";
      const signal = railEvents.read(fragment, activeRid, baseline);
      reportFocus();
      updatePosture();
      if (signal) receiveSignal(signal);
      schedule();
    }

    function fire(kind, signal) {
      guards.routeKind = state.routeKind;
      guards.pose = view?.pose || "stand";
      guards.idleMs = posture.activity === "idle" ? now - lastBusy : 0;
      runner.fire(kind, now, guards, signal);
      if (isVrm() && vrmRailVisible && !doc.hidden && !isModalDimActive() && (kind === "ask.open" || kind === "session.error")) {
        rig?.triggerBreakout?.("bleed", { reason: "rail-alert", target: "rail-alert", duration: 2.6 });
        markVrmActivity();
      }
      if (kind.startsWith("user.")) {
        lastBusy = now;
        nextIdle = now + 45000;
      }
    }

    const vrmSizing = resizeControl(grip, options, () => vrmHeight, invalidated, {
      key: "ws.companion.vrmHeight",
      min: 152,
      max: 360,
      verticalOnly: true,
      active: () => isVrm()
    });

    function resetSize() {
      vrmSizing.reset();
      controls.close();
    }

    function applyLaptopHitStyle(hidden, x, y, w, h, source) {
      if (hidden) {
        lastLaptopHitBox = null;
        if (!lastLaptopHitStyle.hidden) {
          laptopHit.hidden = true;
          lastLaptopHitStyle.hidden = true;
        }
        return;
      }
      const lStr = x + "px", tStr = y + "px", wStr = w + "px", hStr = h + "px";
      if (lastLaptopHitStyle.hidden) { laptopHit.hidden = false; lastLaptopHitStyle.hidden = false; }
      if (lastLaptopHitStyle.left !== lStr) { laptopHit.style.left = lStr; lastLaptopHitStyle.left = lStr; }
      if (lastLaptopHitStyle.top !== tStr) { laptopHit.style.top = tStr; lastLaptopHitStyle.top = tStr; }
      if (lastLaptopHitStyle.width !== wStr) { laptopHit.style.width = wStr; lastLaptopHitStyle.width = wStr; }
      if (lastLaptopHitStyle.height !== hStr) { laptopHit.style.height = hStr; lastLaptopHitStyle.height = hStr; }
      if (lastLaptopHitStyle.source !== source) { laptopHit.dataset.source = source; lastLaptopHitStyle.source = source; }
      lastLaptopHitBox = { x, y, width: w, height: h, source };
    }

    function syncLaptopHit(boundsOverride) {
      if (hit.hidden || !isVrm() || !vrmRailVisible || activeVrmRenderMode() === "roam") {
        applyLaptopHitStyle(true, 0, 0, 0, 0, "");
        return;
      }
      const hitW = Math.max(0, Math.round(bodyBox.width > 0 ? bodyBox.width : Math.max(0, Math.round(size) - VRM_SPLITTER_TRIM_PX)));
      const hitH = Math.max(0, Math.round(bodyBox.height > 0 ? bodyBox.height : vrmHeight));
      if (hitW < 24 || hitH < 24) {
        applyLaptopHitStyle(true, 0, 0, 0, 0, "");
        return;
      }
      const b = boundsOverride !== undefined ? boundsOverride : rig?.getLaptopBounds?.();
      if (b && Number.isFinite(b.width) && Number.isFinite(b.height) && b.width > 0 && b.height > 0) {
        const pad = 4;
        const rawX = Number.isFinite(b.viewportX) && Number.isFinite(bodyBox.x) ? Math.round(b.viewportX - bodyBox.x) : Math.round(b.x || 0);
        const rawY = Number.isFinite(b.viewportY) && Number.isFinite(bodyBox.y) ? Math.round(b.viewportY - bodyBox.y) : Math.round(b.y || 0);
        const x1 = clamp(rawX - pad, 0, Math.max(0, hitW - 24));
        const y1 = clamp(rawY - pad, 0, Math.max(0, hitH - 20));
        const x2 = clamp(rawX + Math.round(b.width) + pad, x1 + 24, hitW);
        const y2 = clamp(rawY + Math.round(b.height) + pad, y1 + 20, hitH);
        applyLaptopHitStyle(false, x1, y1, x2 - x1, y2 - y1, "projected");
        return;
      }
      const fw = Math.min(hitW, Math.max(48, Math.round(hitW * 0.64)));
      const fh = Math.min(hitH, Math.max(32, Math.round(hitH * 0.24)));
      applyLaptopHitStyle(false, Math.round((hitW - fw) * 0.5), Math.max(0, hitH - fh - 2), fw, fh, "fallback");
    }

    function packsChanged() { requestPack(true); }

    function setHitArea(area) {
      const next = area || "";
      if (hitArea === next) return;
      hitArea = next;
      if (next) hit.dataset.area = next;
      else hit.removeAttribute("data-area");
    }

    function activeVrmRenderMode() {
      return rig?.getRenderMode?.() || rig?.getRenderMetrics?.()?.mode || "docked";
    }

    function hitTestVrmPoint(clientX, clientY) {
      if (!isVrm() || !vrmRailVisible || hit.hidden) return null;
      if (!Number.isFinite(clientX) || !Number.isFinite(clientY)) return null;
      const mode = activeVrmRenderMode();
      const bounds = rig?.getCharacterBounds?.();
      if (!bounds || !Number.isFinite(bounds.width) || !Number.isFinite(bounds.height) ||
          bounds.width <= 0 || bounds.height <= 0) {
        return mode === "roam" ? null : "messenger";
      }
      if (Number.isFinite(bounds.viewportX) && Number.isFinite(bounds.viewportY)) {
        const inside = clientX >= bounds.viewportX && clientX <= bounds.viewportX + bounds.width &&
          clientY >= bounds.viewportY && clientY <= bounds.viewportY + bounds.height;
        return inside ? "character" : (mode === "roam" ? null : "messenger");
      }
      if (!Number.isFinite(bounds.x) || !Number.isFinite(bounds.y)) return mode === "roam" ? null : "messenger";
      const bx = Number.isFinite(bodyBox.x) ? bodyBox.x : home.x - size / 2;
      const by = Number.isFinite(bodyBox.y) ? bodyBox.y : home.y - vrmHeight;
      const lx = clientX - bx;
      const ly = clientY - by;
      const inside = lx >= bounds.x && lx <= bounds.x + bounds.width &&
        ly >= bounds.y && ly <= bounds.y + bounds.height;
      return inside ? "character" : (mode === "roam" ? null : "messenger");
    }

    function isCharacterSurfaceTarget(el) {
      return !!(el && (el === character || character.contains(el) || el === hit));
    }

    function trackVrmPointerMove(event) {
      if (!vrmPointer || (Number.isFinite(vrmPointer.id) && event.pointerId !== vrmPointer.id)) return;
      if (!vrmPointer.moved && Math.hypot(event.clientX - vrmPointer.startX, event.clientY - vrmPointer.startY) > 6) {
        vrmPointer.moved = true;
      }
    }

    function finishVrmPointerUp(event) {
      if (!vrmPointer || (Number.isFinite(vrmPointer.id) && event.pointerId !== vrmPointer.id)) return;
      const endX = Number.isFinite(event.clientX) ? event.clientX : vrmPointer.startX;
      const endY = Number.isFinite(event.clientY) ? event.clientY : vrmPointer.startY;
      const dist = Math.hypot(endX - vrmPointer.startX, endY - vrmPointer.startY);
      lastVrmPointer = {
        moved: vrmPointer.moved || dist > 6,
        downArea: vrmPointer.downArea,
        button: vrmPointer.button
      };
      vrmPointer = null;
    }

    function cancelVrmPointer(event) {
      if (!vrmPointer || (Number.isFinite(vrmPointer.id) && event.pointerId !== vrmPointer.id)) return;
      vrmPointer = null;
      lastVrmPointer = { moved: true, downArea: null, button: 0 };
    }

    function isCompanionTarget(el) {
      return !!(el && el !== node && node.contains(el));
    }

    function isPointInCompanionSlot(clientX, clientY) {
      if (!Number.isFinite(clientX) || !Number.isFinite(clientY) || hit.hidden) return false;
      if (!Number.isFinite(bodyBox.x) || !Number.isFinite(bodyBox.y) || !(bodyBox.width > 0) || !(bodyBox.height > 0)) return false;
      return clientX >= bodyBox.x && clientX <= bodyBox.x + bodyBox.width &&
        clientY >= bodyBox.y && clientY <= bodyBox.y + bodyBox.height;
    }

    function setCompanionHover(next) {
      const flag = !!next;
      if (companionHover === flag) return;
      companionHover = flag;
      node.dataset.hover = flag ? "1" : "0";
      if (isVrm() && vrmRailVisible) {
        markVrmActivity();
        schedule();
      }
    }

    function clearRailDock() {
      rail?.removeAttribute("data-companion-dock");
      rail?.style.removeProperty("--companion-slot");
      const slotEl = rail?.querySelector("#rail-companion-slot");
      if (slotEl) slotEl.hidden = true;
    }

    function hideVrmForNarrow() {
      abortVrmBreakout(root?.getAttribute?.("data-rail-collapsed") === "true" ? "rail-collapsed" : "narrow-viewport");
      clearRailDock();
      vrmRailVisible = false;
      vrmPointer = null;
      lastVrmPointer = null;
      setHitArea("");
      node.dataset.dock = "hidden";
      node.dataset.avoiding = "0";
      stageOverlay.hidden = true;
      hit.hidden = true;
      syncLaptopHit();
      controls.close();
      if (decoration) decoration.hidden = true;
      quipCtrl?.hide?.();
      lastQuipPlaying = null;
      lastQuipText = "";
      rig?.stopSpeech?.();
      if (frame) { cancelAnimationFrame(frame); frame = 0; }
      if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
      last = 0;
      lastVrmRenderAt = -Infinity;
      rig?.pause?.();
    }

    function computeRailVrmHeight(railRect) {
      const railH = Math.max(0, railRect?.height || vh);
      let targetH = clamp(Math.round(vh * 0.255), 184, 256);
      if (railH > 0) {
        targetH = Math.min(targetH, Math.max(152, Math.round(railH * 0.34)));
      }
      return Math.round(targetH);
    }

    function layout() {
      dirty = false;
      markedRid = undefined;
      vw = window.innerWidth;
      vh = window.innerHeight;
      dpr = window.devicePixelRatio || 1;
      frameBox = frameElement?.getBoundingClientRect();
      if (!menu.hidden) controls.measure();
      if (!isVrm()) {
        clearRailDock();
        vrmRailVisible = false;
        stageOverlay.hidden = true;
        hit.hidden = true;
        node.dataset.dock = "hidden";
        node.dataset.avoiding = "0";
        home = { x: 0, y: 0, vrm: false, rail: false, hidden: true, avoiding: false };
        syncLaptopHit();
        return;
      }
      const wide = vw >= RAIL_MIN_WIDTH && (!wideMq || wideMq.matches) && root?.getAttribute?.("data-rail-collapsed") !== "true";
      const railRect = rail?.getBoundingClientRect();
      const slotEl = rail?.querySelector("#rail-companion-slot");
      const railStyle = rail && typeof getComputedStyle === "function" ? getComputedStyle(rail) : null;
      const railShown = !!(wide && rail && slotEl && railRect && railRect.width > 0 && railRect.height > 0 &&
        (!railStyle || (railStyle.visibility !== "hidden" && railStyle.display !== "none")));
      if (!railShown) {
        hideVrmForNarrow();
        home = { x: 0, y: 0, vrm: true, rail: false, hidden: true, avoiding: false };
        return;
      }
      const wasVisible = vrmRailVisible;
      vrmRailVisible = true;
      const defaultH = computeRailVrmHeight(railRect);
      const maxRailH = Math.max(152, Math.min(360, Math.round((railRect?.height || vh) * 0.48)));
      const targetH = Math.round(vrmSizing.value(defaultH, Math.max(vw, 400), maxRailH + 24));
      const slotCss = targetH + "px";
      if (rail.style.getPropertyValue("--companion-slot") !== slotCss) rail.style.setProperty("--companion-slot", slotCss);
      if (rail.dataset.companionDock !== "rail-slot") rail.dataset.companionDock = "rail-slot";
      if (slotEl.hidden) slotEl.hidden = false;
      const slotRect = slotEl.getBoundingClientRect();
      const nextW = Math.max(160, Math.round(slotRect.width || railRect.width));
      const nextH = Math.max(140, Math.round(vrmSizing.hasPreferred() ? targetH : (slotRect.height || targetH)));
      const nextVw = Math.max(64, Math.round(vw));
      const nextVh = Math.max(64, Math.round(vh));
      const nextDpr = Math.min(dpr, 2);
      const anchorLeft = Number.isFinite(slotRect.left) && slotRect.width > 0 ? slotRect.left : railRect.left;
      const anchorBottom = Number.isFinite(slotRect.bottom) && slotRect.height > 0 ? slotRect.bottom : railRect.bottom;
      const anchorTop = Number.isFinite(slotRect.top) && slotRect.height > 0 ? slotRect.top : (anchorBottom - nextH);
      const prevHomeX = home.x;
      const prevHomeY = home.y;
      let slotChanged = false;
      size = nextW;
      vrmHeight = nextH;
      const viewportChanged = nextVw !== lastVrmVw || nextVh !== lastVrmVh || nextDpr !== lastVrmDpr;
      const anchorChanged = nextW !== lastVrmW || nextH !== lastVrmH ||
        !Number.isFinite(lastVrmAnchorLeft) || Math.abs(anchorLeft - lastVrmAnchorLeft) > 0.5 ||
        !Number.isFinite(lastVrmAnchorTop) || Math.abs(anchorTop - lastVrmAnchorTop) > 0.5;
      if (typeof rig?.setViewport === "function" && typeof rig?.setAnchorRect === "function") {
        if (viewportChanged) {
          lastVrmVw = nextVw;
          lastVrmVh = nextVh;
          lastVrmDpr = nextDpr;
          rig.setViewport(nextVw, nextVh, nextDpr);
          slotChanged = true;
        }
        if (anchorChanged) {
          lastVrmW = nextW;
          lastVrmH = nextH;
          lastVrmAnchorLeft = anchorLeft;
          lastVrmAnchorTop = anchorTop;
          rig.setAnchorRect({ left: anchorLeft, top: anchorTop, width: nextW, height: nextH });
          slotChanged = true;
        }
      } else if (nextW !== lastVrmW || nextH !== lastVrmH || nextDpr !== lastVrmDpr) {
        lastVrmW = nextW;
        lastVrmH = nextH;
        lastVrmDpr = nextDpr;
        rig?.resize?.(size, vrmHeight, nextDpr);
        slotChanged = true;
      }
      home = { x: anchorLeft + size / 2, y: anchorBottom, vrm: true, rail: true, hidden: false, avoiding: false };
      if (Math.abs(home.x - prevHomeX) > 0.5 || Math.abs(home.y - prevHomeY) > 0.5) slotChanged = true;
      position.x = home.x;
      position.y = home.y;
      node.dataset.dock = "rail-slot";
      node.dataset.avoiding = "0";
      if (slotChanged && wasVisible && !doc.hidden) {
        markVrmActivity();
        lastVrmRenderAt = -Infinity;
      }
      if (!wasVisible) {
        stageOverlay.hidden = false;
        hit.hidden = false;
        if (!doc.hidden) {
          rig?.resume?.();
          markVrmActivity();
        }
      }
      if (latestPhoneSnap && !C.reflex?.suppressPhoneSnapshot?.(latestPhoneSnap)) rig?.setPhoneState?.(latestPhoneSnap);
      if (slotChanged || !wasVisible) {
        bodyBox.width = Math.max(0, Math.round(size) - VRM_SPLITTER_TRIM_PX);
        bodyBox.height = vrmHeight;
        bodyBox.x = anchorLeft;
        bodyBox.y = anchorBottom - vrmHeight;
        syncLaptopHit();
      }
      window.WsCompanionMessenger?.reposition?.();
    }

    function invalidated() {
      dirty = true;
      if (isVrm() && !doc.hidden && !cancel.signal.aborted) {
        const wideNow = window.innerWidth >= RAIL_MIN_WIDTH && (!wideMq || wideMq.matches) && root?.getAttribute?.("data-rail-collapsed") !== "true";
        if (wideNow !== vrmRailVisible) {
          layout();
        } else if (vrmRailVisible) {
          const slotEl = rail?.querySelector("#rail-companion-slot");
          const r = slotEl && !slotEl.hidden ? slotEl.getBoundingClientRect() : null;
          if (r && r.width > 0 && r.height > 0) {
            const w = Math.max(160, Math.round(r.width));
            const h = Math.max(140, Math.round(r.height));
            if (w !== lastVrmW || h !== lastVrmH ||
                Math.abs(r.left + w / 2 - home.x) > 0.5 || Math.abs(r.bottom - home.y) > 0.5) {
              markVrmActivity();
              lastVrmRenderAt = -Infinity;
            }
          }
        }
      }
      schedule();
    }
    const railResize = new ResizeObserver(invalidated);
    let observed = [];
    function observeRailLayout() {
      const nodes = rail ? [rail, ...rail.querySelectorAll(".rail-session-panel, .rlist, .rfoot, .rws-unreg, #rail-companion-slot")] : [];
      if (nodes.length === observed.length && nodes.every((item, i) => item === observed[i])) return;
      railResize.disconnect();
      nodes.forEach(el => railResize.observe(el));
      observed = nodes;
    }
    const railChanges = new MutationObserver(() => {
      if (isModalDimActive()) abortVrmBreakout("modal-dim");
      observeRailLayout();
      invalidated();
    });
    if (rail) {
      railChanges.observe(rail, { childList: true, subtree: true, attributes: true, attributeFilter: ["open", "class"] });
      rail.addEventListener("scroll", invalidated, { ...options, capture: true });
      rail.addEventListener("transitionend", invalidated, options);
      observeRailLayout();
    }
    railChanges.observe(root, { attributes: true, attributeFilter: ["class", "data-rail-collapsed", "data-fdim"] });
    window.addEventListener("resize", invalidated, options);
    wideMq?.addEventListener?.("change", invalidated, options);

    function railLandmark(id) {
      if (markedRid === id) return railMark;
      markedRid = id;
      railMark = null;
      if (!id || !rail) return railMark;
      const row = rail.querySelector('.rs[data-rid="' + CSS.escape(id) + '"]');
      let rect = row?.getBoundingClientRect();
      const parent = row?.closest(".rkids")?.previousElementSibling;
      if ((!rect?.width || !rect.height) && parent?.matches(railRowSelector)) rect = parent.getBoundingClientRect();
      if (rect?.width && rect.height && rect.right > 0 && rect.bottom > 0 && rect.left < vw && rect.top < vh) {
        railMark = { x: rect.left + rect.width / 2, y: rect.top };
      }
      return railMark;
    }

    function gazeMark(key, playing) {
      const signal = playing?.signal;
      const rid = signal?.rid || (!playing ? posture.rid : "");
      if (key === "rail-alert") return railLandmark(rid);
      if (key === "whiteboard-ask" && rid) {
        return (signal?.source === "frame" || rid === activeRid ? marks[key] : null) || railLandmark(rid);
      }
      return C.own(marks, key === "caret" ? "composer-top" : key);
    }

    function measureCharacter() {
      if (activeVrmRenderMode() === "roam") {
        const cb = rig?.getCharacterBounds?.();
        if (cb && Number.isFinite(cb.viewportX) && Number.isFinite(cb.viewportY) && cb.width > 0 && cb.height > 0) {
          bodyBox.x = cb.viewportX;
          bodyBox.y = cb.viewportY;
          bodyBox.width = cb.width;
          bodyBox.height = cb.height;
          return;
        }
      }
      // Trim 4px on the right so Variant D .rail-splitter (left: calc(--rail-w - 4px)) is never blocked.
      bodyBox.width = Math.max(0, Math.round(size) - VRM_SPLITTER_TRIM_PX);
      bodyBox.height = vrmHeight;
      bodyBox.x = position.x - size / 2;
      bodyBox.y = position.y - vrmHeight;
    }

    let lastHitW = "", lastHitH = "", lastHitTransform = "";
    function placeCharacter(seconds, extra) {
      rig.setGaze?.(gaze);
      view.render(seconds, gaze, null, extra);
      // Re-read bodyBox after view.render so a natural roam->docked or modalDim
      // transition inside coLead.step() updates hit geometry on the exact same frame.
      const { x, y, width, height } = bodyBox;
      const wStr = width + "px";
      const hStr = height + "px";
      const tStr = "translate3d(" + x + "px," + y + "px,0) rotate(0rad) scale(1,1)";
      if (wStr !== lastHitW) { hit.style.width = wStr; lastHitW = wStr; }
      if (hStr !== lastHitH) { hit.style.height = hStr; lastHitH = hStr; }
      if (tStr !== lastHitTransform) { hit.style.transform = tStr; lastHitTransform = tStr; }
      controls.place(position.x + width / 2 + 6, y + height, vw, vh);
    }

    function propAction(item) { return typeof item === "string" ? item : item?.id; }

    function setBeat(next, playing) {
      viewBeat = next;
      viewPlaying = playing;
      beat = next;
      viewStart = now;
      const renderPose = next.pose || "stand";
      view = rig.view(renderPose, next.gesture, next.expression || "idle", []);
      markVrmActivity();
      node.dataset.pose = view.pose;
      node.dataset.scenario = playing?.entry.id || "";
      const rawFx = rig.prop?.(propAction(next.fx), "fx");
      fx = rawFx?.data ? rawFx : { ...(rawFx || { drawable: false, draw() {} }), data: C.own(C.fxDefaults, propAction(next.fx)) };
      lastCount = null;
      const nextQuip = typeof next.quip === "string" ? next.quip.trim() : "";
      if (quipCtrl) { if (nextQuip) quipCtrl.set(nextQuip); else quipCtrl.hide(); }
      if (nextQuip) {
        const sameUtterance = !!(playing && playing === lastQuipPlaying && nextQuip === lastQuipText);
        if (!sameUtterance) {
          lastQuipPlaying = playing || null;
          lastQuipText = nextQuip;
          const beatMs = playing?.until !== undefined ? Math.max(0, playing.until - now) : (Number.isFinite(next.ms) ? next.ms : 0);
          const estMs = C.vrmSpeech?.estimateDurationMs?.(nextQuip) || 0;
          const durationMs = beatMs > 0 && estMs > 0 ? Math.min(estMs, beatMs) : (beatMs > 0 ? beatMs : undefined);
          rig?.startSpeech?.(nextQuip, durationMs ? { durationMs } : undefined);
        }
      } else if (lastQuipText) {
        lastQuipPlaying = null;
        lastQuipText = "";
        rig?.stopSpeech?.();
      }
    }

    function effects(playing, progress, age) {
      const def = fx?.data, count = playing?.count || 1;
      if (!playing) progress = def?.kind === "float" ? age % 2.3 / 2.3 : 0;
      if (!def && count < 2) {
        if (decoration) decoration.hidden = true;
      } else {
        if (!decoration) {
          decoration = doc.createElement("div");
          decoration.className = "ws-companion-fx";
          decoration.setAttribute("aria-hidden", "true");
          node.insertBefore(decoration, menu);
        }
        if (lastCount !== count) {
          lastCount = count;
          decoration.replaceChildren();
          const glyphs = def?.kind === "particles" && Array.isArray(def.glyphs) ? def.glyphs : [def?.text || ""];
          for (const text of glyphs.slice(0, 8)) {
            const icon = doc.createElement("span");
            icon.textContent = typeof text === "string" ? text : "";
            decoration.append(icon);
          }
          if (count > 1) decoration.append("×" + count);
          decoration.style.color = typeof def?.color === "string" ? def.color : "";
          decoration.dataset.kind = def?.kind || "badge";
          decoration.hidden = false;
          fxWidth = decoration.offsetWidth || 36;
          fxHeight = decoration.offsetHeight || 24;
        }
        decoration.hidden = false;
        const padX = def?.kind === "particles" ? 36 : 8;
        const padTop = def?.kind === "particles" ? 18 : 8;
        const fxW = fxWidth || 36;
        const fxH = fxHeight || 24;
        // Keep FX badges neatly perched near the upper-right of the bust,
        // anchored in document.body so .rail { overflow: hidden } never clips them.
        const minX = Math.max(padX, bodyBox.x + 12);
        const maxX = Math.max(minX, Math.min(vw - fxW - padX, bodyBox.x + bodyBox.width + 24));
        const fxX = clamp(position.x + size * 0.24, minX, maxX);
        const rawY = bodyBox.y + Math.round(vrmHeight * 0.14) - Math.round(Math.min(24, vrmHeight * 0.09) * progress);
        const minY = Math.max(padTop, bodyBox.y - 12);
        const maxY = Math.max(minY, Math.min(vh - fxH - 8, bodyBox.y + bodyBox.height - fxH - 8));
        const fxY = clamp(rawY, minY, maxY);
        decoration.style.transform = "translate3d(" + Math.round(fxX) + "px," + Math.round(fxY) + "px,0)";
        decoration.style.opacity = String(Math.min(1, (1 - progress) * 4, !playing && progress ? progress * 12 : 1));
        if (def?.kind === "particles") {
          const nodes = decoration.children;
          for (let i = 0; i < nodes.length; i++) {
            nodes[i].style.transform = "translate(" + (i - (nodes.length - 1) / 2) * progress * 52 +
              "px," + (-Math.sin(progress * Math.PI) * (10 + i * 3)) + "px)";
          }
        }
      }
      if (quipCtrl?.isVisible()) {
        quipCtrl.position({ vw, vh, isVrm: true, projectedBounds: rig?.getCharacterBounds?.(), bodyBox, position, vrmHeight, size });
      }
    }

    function look(age, dt, playing) {
      const key = beat.gaze;
      let x = home.rail && !cursorSeen ? 0.24 : (cursor.x - position.x) / 150;
      let y = home.rail && !cursorSeen ? -0.06 : (cursor.y - position.y + vrmHeight * 0.6) / 120;
      const mark = gazeMark(key, playing);
      if (mark) {
        x = (mark.x - position.x) / 160;
        y = (mark.y - position.y + vrmHeight * 0.61) / 160;
      } else if (key === "scan") { x = Math.sin(age * 3); y = 0.2; }
      else if (key === "up" || key === "down") { x = 0; y = key === "up" ? -1 : 1; }
      const easing = 1 - Math.exp(-dt / 75);
      gaze.x = mix(gaze.x, clamp(x, -1, 1), easing);
      gaze.y = mix(gaze.y, clamp(y, -1, 1), easing);
    }

    function animate(stamp) {
      frame = 0;
      if (doc.hidden || cancel.signal.aborted || rig?.isContextLost?.()) return;
      if (!isVrm()) return;
      if (dirty) layout();
      if (!vrmRailVisible) return;
      const co = rig?.getCoLeadState?.();
      const mode = activeVrmRenderMode();
      const breakoutActive = !!(co?.breakoutActive || (mode && mode !== "docked"));
      const coActive = !!(breakoutActive || (co && (co.knockActive || co.swapActive || co.dizzyActive || (co.phoneMode && co.phoneMode !== "desk"))));
      const clipOneShot = !!rig?.isClipOneShotActive?.();
      const speaking = !!rig?.isSpeaking?.();
      const activeNow = !!viewPlaying || posture.activity !== "idle" || coActive || clipOneShot || speaking ||
        Math.abs(position.x - home.x) > 0.5 || Math.abs(position.y - home.y) > 0.5;
      if (activeNow) markVrmActivity();
      else if (wasVrmSpeaking && !speaking) lastVrmActivityAt = performance.now() - VRM_IDLE_AFTER_MS;
      wasVrmSpeaking = speaking;
      const idleElapsed = performance.now() - lastVrmActivityAt;
      vrmIdleMode = !activeNow && idleElapsed >= VRM_IDLE_AFTER_MS;
      vrmBreakoutActive = breakoutActive;
      const targetFps = breakoutActive ? VRM_BREAKOUT_FPS : (vrmIdleMode ? VRM_IDLE_FPS : VRM_ACTIVE_FPS);
      vrmTargetFps = targetFps;
      const minInterval = 1000 / targetFps;
      const jitterSlack = targetFps >= 60 ? 2 : (targetFps >= 30 ? 5.5 : 4);
      if (lastVrmRenderAt > -Infinity && stamp - lastVrmRenderAt < minInterval - jitterSlack) {
        schedule(stamp);
        return;
      }
      lastVrmRenderAt = stamp;
      const dt = last ? clamp(stamp - last, 0, vrmIdleMode ? 200 : 50) : 16;
      now += dt;
      last = stamp;
      if (posture.activity !== "idle") nextIdle = now + 45000;
      else if (now >= nextIdle) { fire("idle.long"); nextIdle = now + 45000; }
      const playing = runner.tick(now, false);
      const beats = timing.passive;
      const idleMs = now - lastBusy;
      const dozing = posture.activity === "idle" && idleMs > 45000 && (idleMs - 45000) % 45000 < 32000;
      const passive = dozing ? beats.doze : C.own(beats, posture.activity) || beats.idle;
      const next = playing?.beat || passive;
      if (viewBeat !== next || viewPlaying !== playing) setBeat(next, playing);
      position.x = home.x;
      position.y = home.y;
      const age = (now - viewStart) / 1000;
      const progress = playing?.beat.ms ? clamp((now - playing.start) / playing.beat.ms, 0, 1) : playing ? 0 : age % 2.3 / 2.3;
      measureCharacter();
      look(age, dt, playing);
      if (Math.abs(gaze.x - lastVrmGazeX) > 0.015 || Math.abs(gaze.y - lastVrmGazeY) > 0.015) {
        lastVrmGazeX = gaze.x;
        lastVrmGazeY = gaze.y;
        markVrmActivity();
      }
      const vrmExtra = {
        progress,
        age,
        beat: next,
        playing,
        position: { x: position.x, y: position.y },
        marks,
        viewport: { width: vw, height: vh },
        modalDim: isModalDimActive()
      };
      placeCharacter(age, vrmExtra);
      effects(playing, progress, age);
      schedule(stamp);
    }

    function schedule(stamp) {
      if (frame || idleTimer || !isVrm() || doc.hidden || cancel.signal.aborted || rig?.isContextLost?.() || !vrmRailVisible) return;
      if (vrmIdleMode) {
        const nowMs = typeof stamp === "number" ? stamp : performance.now();
        const elapsedSinceRender = lastVrmRenderAt > -Infinity ? Math.max(0, nowMs - lastVrmRenderAt) : 1000 / VRM_IDLE_FPS;
        const remaining = (1000 / VRM_IDLE_FPS) - elapsedSinceRender;
        if (remaining <= 20) {
          frame = requestAnimationFrame(animate);
          return;
        }
        const delay = Math.max(16, Math.round(remaining - 10));
        idleTimer = setTimeout(() => {
          idleTimer = 0;
          if (!frame && isVrm() && !doc.hidden && !cancel.signal.aborted && vrmRailVisible) frame = requestAnimationFrame(animate);
        }, delay);
        return;
      }
      frame = requestAnimationFrame(animate);
    }
    function captureCursor() {
      frameInput?.abort();
      frameInput = null;
      const body = frameElement?.contentDocument;
      if (doc.hidden || !body) return;
      frameInput = new AbortController();
      body.addEventListener("pointermove", event => {
        cursorSeen = true;
        cursor.x = event.clientX + (frameBox?.left || 0);
        cursor.y = event.clientY + (frameBox?.top || 0);
        setCompanionHover(false);
        if (isVrm() && vrmRailVisible) {
          markVrmActivity();
          schedule();
        }
      }, { signal: frameInput.signal, passive: true });
    }
    function trackFrame(element) {
      frameElement = element;
      frameBox = element?.getBoundingClientRect();
      captureCursor();
    }
    doc.addEventListener("visibilitychange", () => {
      captureCursor();
      if (doc.hidden) {
        abortVrmBreakout("hidden");
        cancelAnimationFrame(frame);
        if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
        frame = 0;
        last = 0;
        lastVrmRenderAt = -Infinity;
        quipCtrl?.hide?.();
        lastQuipPlaying = null;
        lastQuipText = "";
        rig?.stopSpeech?.();
        rig?.pause?.();
      } else {
        if (isVrm() && vrmRailVisible) {
          rig?.resume?.();
          markVrmActivity();
        }
        invalidated();
      }
    }, options);
    node.addEventListener("pointerover", event => {
      if (isCompanionTarget(event.target)) setCompanionHover(true);
    }, { ...options, passive: true });
    node.addEventListener("pointerout", event => {
      if (!isCompanionTarget(event.relatedTarget) && !isPointInCompanionSlot(event.clientX, event.clientY)) {
        setCompanionHover(false);
        setHitArea("");
      }
    }, { ...options, passive: true });
    doc.addEventListener("pointermove", event => {
      cursorSeen = true;
      cursor.x = event.clientX;
      cursor.y = event.clientY;
      trackVrmPointerMove(event);
      setCompanionHover(isCompanionTarget(event.target) || isPointInCompanionSlot(event.clientX, event.clientY));
      if (isVrm() && vrmRailVisible) {
        if (isCharacterSurfaceTarget(event.target)) {
          setHitArea(hitTestVrmPoint(event.clientX, event.clientY));
        } else {
          setHitArea("");
        }
        markVrmActivity();
        schedule();
      } else {
        setHitArea("");
      }
    }, { ...options, passive: true });
    doc.addEventListener("pointerup", finishVrmPointerUp, { ...options, passive: true });
    doc.addEventListener("pointercancel", cancelVrmPointer, { ...options, passive: true });
    doc.documentElement?.addEventListener?.("pointerleave", () => {
      setCompanionHover(false);
      setHitArea("");
    }, { ...options, passive: true });

    function returnHome() {
      abortVrmBreakout("return-home");
      runner.clear();
      controls.close();
      invalidated();
    }
    character.addEventListener("pointerdown", event => {
      if (event.button !== 0) return;
      controls.close();
      if (!isVrm() || !home.rail) return;
      vrmPointer = {
        id: event.pointerId,
        button: event.button,
        startX: event.clientX,
        startY: event.clientY,
        moved: false,
        downArea: hitTestVrmPoint(event.clientX, event.clientY)
      };
      lastVrmPointer = null;
    }, options);
    character.addEventListener("pointermove", event => {
      if (!isVrm() || !home.rail) return;
      trackVrmPointerMove(event);
      setHitArea(hitTestVrmPoint(event.clientX, event.clientY));
    }, options);
    function drop(event) {
      if (!isVrm() || !home.rail) return;
      if (event.type === "pointerup") finishVrmPointerUp(event);
      else cancelVrmPointer(event);
    }
    for (const name of ["pointerup", "pointercancel", "lostpointercapture"]) character.addEventListener(name, drop, options);
    character.addEventListener("click", event => {
      const ptr = lastVrmPointer;
      lastVrmPointer = null;
      if (!isVrm() || !home.rail) return;
      markVrmActivity();
      if (event?.button !== undefined && event.button !== 0) return;
      if (ptr && (ptr.moved || ptr.button !== 0)) return;
      const hasCoords = Number.isFinite(event?.clientX) && Number.isFinite(event?.clientY) &&
        (event.clientX !== 0 || event.clientY !== 0 || !!ptr);
      const renderMode = activeVrmRenderMode();
      let area = ptr ? ptr.downArea : (hasCoords ? hitTestVrmPoint(event.clientX, event.clientY) : "character");
      if (renderMode === "roam" && hasCoords && typeof rig?.raycastAt === "function") {
        const ray = rig.raycastAt(event.clientX, event.clientY);
        area = ray?.hit ? "character" : null;
      }
      if (area === "messenger") {
        controls.close();
        window.WsCompanionMessenger?.toggle?.(chatBtn);
        schedule();
        return;
      }
      if (area !== "character") return;
      // Pure cosmetic glass knock: NEVER opens the messenger popup or menu.
      const co = rig?.getCoLeadState?.();
      const isSleepy = beat?.expression === "idle_doze" || co?.mode === "sleepy" || co?.sleepyWeight > 0.35 ||
        latestPhoneSnap?.state === "laptop_sleepy";
      const res = rig?.triggerKnock?.({ sleepy: isSleepy });
      const label = res?.wokeFromSleepy
        ? tOr("js.companion.knock.wakeup", "화들짝!")
        : res?.kind === "annoyed_tap"
          ? tOr("js.companion.knock.annoyed", "콕!")
          : tOr("js.companion.knock.cue", "톡톡");
      spawnKnockFx(event?.clientX, event?.clientY, label);
      if (typeof fetch === "function") {
        fetch("/api/companion/knock", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            kind: typeof res?.kind === "string" && res.kind ? res.kind : "knock_startle",
            count: Number.isFinite(res?.count) && res.count > 0 ? res.count : 1
          })
        }).catch(() => {});
      }
      schedule();
    }, options);
    character.addEventListener("dblclick", () => { markVrmActivity(); returnHome(); }, options);

    if (window.WsCompanionMessenger && typeof window.WsCompanionMessenger.mount === "function") {
      window.WsCompanionMessenger.mount({
        getAnchorRect() {
          const slotEl = rail?.querySelector("#rail-companion-slot");
          if (slotEl && !slotEl.hidden && typeof slotEl.getBoundingClientRect === "function") {
            const r = slotEl.getBoundingClientRect();
            if (r && r.width > 0 && r.height > 0) return r;
          }
          return typeof hit.getBoundingClientRect === "function" ? hit.getBoundingClientRect() : null;
        },
        getChatButton() { return chatBtn; },
        isToggleTarget(target, event) {
          if (target && (target === laptopHit || laptopHit.contains(target))) return true;
          if (!isVrm() || !vrmRailVisible || hit.hidden) return false;
          if (!isCharacterSurfaceTarget(target)) return false;
          const x = event?.clientX, y = event?.clientY;
          if (!Number.isFinite(x) || !Number.isFinite(y)) return false;
          return hitTestVrmPoint(x, y) === "messenger";
        },
        openSettings: openSettings || null,
        onOpenChange(isOpen) {
          C.messengerPresence?.set?.(isOpen);
          const flag = isOpen ? "true" : "false";
          chatBtn.setAttribute("aria-expanded", flag);
          chatBtn.setAttribute("aria-pressed", flag);
          laptopHit.setAttribute("aria-expanded", flag);
          laptopHit.setAttribute("aria-pressed", flag);
          if (isVrm() && vrmRailVisible) {
            markVrmActivity();
            schedule();
          }
        },
        onSnapshot(snap) {
          phoneState(snap);
        }
      });
    }

    mountedRailObserver = observeRail;
    if (rail) observeRail(rail, activeRid, true);
    let packChannel = null;
    if (typeof BroadcastChannel === "function") {
      try {
        packChannel = new BroadcastChannel("ws-companion-packs");
        packChannel.addEventListener("message", ev => {
          if (ev?.data?.type === "companion-packs-changed") packsChanged();
        });
      } catch (_) { packChannel = null; }
    }
    requestPack();
    const api = {
      apply, reset, context, trackFrame, command, phoneState, setMood, closeMenu: controls.close,
      packsChanged, resetSize, returnHome,
      triggerBreakout(mode, spec) {
        if (!isVrm() || !vrmRailVisible || doc.hidden || isModalDimActive()) return "docked";
        const res = rig?.triggerBreakout?.(mode, spec) ?? "docked";
        node.dataset.renderMode = res;
        syncLaptopHit();
        markVrmActivity();
        lastVrmRenderAt = -Infinity;
        schedule();
        return res;
      },
      abortBreakout(reason) { return abortVrmBreakout(reason); },
      setVrmRenderMode(mode) {
        const res = rig?.setRenderMode?.(mode) ?? "docked";
        node.dataset.renderMode = res;
        syncLaptopHit();
        if (isVrm() && vrmRailVisible && !doc.hidden) {
          markVrmActivity();
          lastVrmRenderAt = -Infinity;
          schedule();
        }
        return res;
      },
      wake() {
        if (isVrm() && vrmRailVisible && !doc.hidden) {
          markVrmActivity();
          schedule();
        }
      },
      debugState() {
        const slotEl = rail?.querySelector("#rail-companion-slot");
        const slotRect = slotEl && !slotEl.hidden ? slotEl.getBoundingClientRect() : null;
        return {
          renderer: rig?.renderer || "none",
          pack: model?.id || "",
          dock: node.dataset.dock || "",
          hidden: hit.hidden,
          vrmRailVisible,
          size,
          vrmHeight,
          home: { ...home },
          position: { ...position },
          railSlotRect: slotRect ? { left: slotRect.left, top: slotRect.top, right: slotRect.right, bottom: slotRect.bottom, width: slotRect.width, height: slotRect.height } : null,
          avoiding: false,
          companionHover,
          vrmIdleMode,
          vrmBreakoutActive,
          vrmTargetFps,
          hitBox: { x: bodyBox.x, y: bodyBox.y, width: bodyBox.width, height: bodyBox.height },
          laptopHitBox: lastLaptopHitBox ? { ...lastLaptopHitBox } : null,
          unreadClient: latestPhoneSnap?.unreadClient || 0,
          messengerOpen: !!window.WsCompanionMessenger?.isOpen?.(),
          vrm: rig?.debugState?.() || null,
          projectedBounds: isVrm() ? (rig?.getCharacterBounds?.() || null) : null
        };
      },
      dispose() {
        if (mountedRailObserver === observeRail) mountedRailObserver = null;
        if (mountedStage === api) mountedStage = null;
        for (const tid of knockTimers) clearTimeout(tid);
        knockTimers.clear();
        window.WsCompanionMessenger?.dispose?.();
        C.messengerPresence?.set?.(false);
        try { packChannel?.close?.(); } catch (_) { /* ignore */ }
        packChannel = null;
        cancel.abort();
        frameInput?.abort();
        cancelAnimationFrame(frame);
        if (idleTimer) { clearTimeout(idleTimer); idleTimer = 0; }
        lastQuipPlaying = null;
        lastQuipText = "";
        rig?.stopSpeech?.();
        if (typeof rig?.dispose === "function") rig.dispose();
        rig = null;
        railChanges.disconnect();
        railResize.disconnect();
        clearRailDock();
        loader.dispose();
        quipCtrl?.dispose?.();
        node.remove();
        C.focus?.show("", "");
      }
    };
    mountedStage = api;
    return api;
  }

  const vrmSetRenderMode = C.setVrmRenderMode;
  const vrmSetMood = C.setCompanionMood;
  const vrmTriggerBreakout = C.triggerVrmBreakout;
  const vrmAbortBreakout = C.abortVrmBreakout;
  Object.assign(C, { mount, railSignals, signalPairs, resizeControl, phoneSnapNewer,
    debugStage() { return mountedStage?.debugState?.() || null; },
    setVrmRenderMode(mode) { return mountedStage ? mountedStage.setVrmRenderMode(mode) : (vrmSetRenderMode?.(mode) ?? "docked"); },
    setCompanionMood(mood) { return mountedStage ? mountedStage.setMood(mood) : (vrmSetMood?.(mood) ?? null); },
    triggerVrmBreakout(mode, spec) { return mountedStage ? mountedStage.triggerBreakout(mode, spec) : (vrmTriggerBreakout?.(mode, spec) ?? "docked"); },
    abortVrmBreakout(reason) { return mountedStage ? mountedStage.abortBreakout(reason) : (vrmAbortBreakout?.(reason) ?? false); },
    wakeStage() { mountedStage?.wake?.(); },
    phoneState(snap) { mountedStage?.phoneState?.(snap); },
    toggleMessenger() { return window.WsCompanionMessenger?.toggle?.() ?? false; },
    openMessenger() { return window.WsCompanionMessenger?.open?.() ?? false; },
    closeMessenger() { return window.WsCompanionMessenger?.close?.() ?? false; },
    hasRailObserver() { return !!mountedRailObserver; },
    observeRail(fragment, activeRid, baseline) { mountedRailObserver?.(fragment, activeRid, baseline); } });
})(window.WsCompanion);
