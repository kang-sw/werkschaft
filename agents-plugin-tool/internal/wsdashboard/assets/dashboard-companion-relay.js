  var companionRelayEnabled = false, companionRelaySuspended = false, compactInputRelay = null;
  function isCompactFrame() {
    return (typeof compact !== "undefined" && !!compact) || doc.documentElement?.getAttribute?.("data-compact") === "1";
  }
  function syncCompactInputRelay() {
    if (companionRelaySuspended || !isCompactFrame() || typeof shPost !== "function") {
      if (compactInputRelay) { compactInputRelay.dispose(); compactInputRelay = null; }
      return;
    }
    if (!compactInputRelay) compactInputRelay = startCompactInputRelay();
  }
  function companionRelayGate(enabled) {
    companionRelayEnabled = !!enabled;
    if (companionRelayEnabled && !companionRelaySuspended && !companionRelay) companionRelay = startCompanionRelay();
    else if (!companionRelayEnabled && companionRelay) { companionRelay.dispose(); companionRelay = null; }
  }
  if (typeof onSessionReset === "function") onSessionReset(function () {
    companionRelaySuspended = true;
    if (companionRelay) { companionRelay.dispose(); companionRelay = null; }
    if (compactInputRelay) { compactInputRelay.dispose(); compactInputRelay = null; }
  });
  if (typeof onSessionBoot === "function") onSessionBoot(function () {
    companionRelaySuspended = false;
    companionRelayGate(companionRelayEnabled);
    syncCompactInputRelay();
  });

  function createRelayInputTracker(onChange) {
    var TYPING_COOLDOWN_MS = 2500;
    var VALID_SOURCES = { browser: true, desktop: true, none: true };
    var VALID_SURFACES = { "main-composer": true, "companion-messenger": true, whiteboard: true, none: true };
    var VALID_STAGES = { idle: true, recording: true, transcribing: true, refining: true };
    var NON_TEXT_INPUT_TYPES = { password: true, hidden: true, checkbox: true, radio: true, range: true, color: true, file: true, button: true, submit: true, reset: true };
    var typedTimer = 0, typedUntil = 0, typingComposing = false, composingTarget = null;
    var lastTypedMs = 0, typingSurface = "none", typingSource = "none";
    var voiceState = { active: false, stage: "idle", source: "none", surface: "none" };
    var lastVoiceEdge = "", lastTypingEdge = "", unsubVoice = null;

    function cleanEnum(v, allowed, fallback) {
      return typeof v === "string" && Object.prototype.hasOwnProperty.call(allowed, v) ? v : fallback;
    }
    function detectInputSource() {
      var voice = window.WsVoiceInput;
      if (voice && typeof voice.detectVoiceSource === "function") {
        return cleanEnum(voice.detectVoiceSource(null, { window: window, document: doc }), VALID_SOURCES, "browser");
      }
      try {
        if (window.WsVoiceNative?.isDesktop?.() || (window.werkschaftSecondary !== true && window.WsDesktopCaps?.present?.()) ||
            window.werkschaftDesktop || window.chrome?.webview ||
            /Werkschaft\//i.test(window.navigator?.userAgent || "")) {
          return "desktop";
        }
      } catch (_) {}
      return "browser";
    }
    function isIgnoredTextTarget(target) {
      if (!target) return true;
      var tag = typeof target.tagName === "string" ? target.tagName.toUpperCase() : "";
      if (tag === "INPUT") {
        var typ = typeof target.type === "string" ? target.type.toLowerCase() : "text";
        if (Object.prototype.hasOwnProperty.call(NON_TEXT_INPUT_TYPES, typ)) return true;
      }
      return false;
    }
    function surfaceOfTarget(target) {
      if (isIgnoredTextTarget(target)) return "none";
      var compactDoc = isCompactFrame();
      if (typeof target.closest === "function") {
        if (target.closest(".ccomp-real, [data-companion-messenger], .companion-messenger")) return "companion-messenger";
        if (target.closest("#r-board, #bgal, #bcol, #drawer, .bpop, .board-popup, .bpc, #mnote, .mnote, [data-board-popup], [data-whiteboard]")) return "whiteboard";
        if (target.closest("#composer, #ctext, .cfield")) return compactDoc ? "companion-messenger" : "main-composer";
      }
      // Check #composer textarea before generic matches so minimal { matches: () => true } mocks stay main-composer.
      if (target.matches?.("#composer textarea")) return compactDoc ? "companion-messenger" : "main-composer";
      if (target.id === "mnote" || target.id === "bpop") return "whiteboard";
      if (target.id === "composer" || target.id === "ctext") return compactDoc ? "companion-messenger" : "main-composer";
      if (target.matches?.("#ctext, #composer [contenteditable], .cfield textarea, .cfield [contenteditable], .wsc-editor")) {
        return compactDoc ? "companion-messenger" : "main-composer";
      }
      if (target.matches?.(".ccomp-real textarea, .ccomp-real input, .ccomp-real [contenteditable], [data-companion-messenger] textarea, [data-companion-messenger] [contenteditable]")) {
        return "companion-messenger";
      }
      if (target.matches?.("#mnote, .mnote textarea, .mnote [contenteditable], .bpop textarea, .bpop input, .bpop [contenteditable], .board-popup textarea, .board-popup [contenteditable], #r-board textarea, #r-board [contenteditable], #bgal textarea, #bcol textarea, #drawer textarea, [data-whiteboard] textarea, [data-whiteboard] [contenteditable], [data-board-popup] textarea, [data-board-popup] [contenteditable]")) {
        return "whiteboard";
      }
      if (compactDoc && typeof target.closest === "function" && target.closest("textarea, input, [contenteditable]")) {
        return "companion-messenger";
      }
      if (doc.body?.classList?.contains?.("whiteboard-only") && target.matches?.("textarea, input, [contenteditable]")) {
        return "whiteboard";
      }
      return "none";
    }
    function sanitizeVoice(raw) {
      var r = raw && typeof raw === "object" ? raw : {};
      var stage = cleanEnum(r.stage, VALID_STAGES, "idle");
      var act = stage !== "idle" && r.active !== false;
      return {
        active: act,
        stage: act ? stage : "idle",
        source: cleanEnum(r.source, VALID_SOURCES, "none"),
        surface: cleanEnum(r.surface, VALID_SURFACES, "none")
      };
    }
    function typingSnapshot() {
      var act = !!(typingComposing || performance.now() < typedUntil);
      return {
        active: act,
        lastTypedMs: Math.max(0, Math.round(lastTypedMs || 0)),
        source: cleanEnum(typingSource, VALID_SOURCES, "none"),
        surface: cleanEnum(typingSurface, VALID_SURFACES, "none")
      };
    }
    function startTypingCooldown() {
      typedUntil = performance.now() + TYPING_COOLDOWN_MS;
      clearTimeout(typedTimer);
      typedTimer = setTimeout(onChange, TYPING_COOLDOWN_MS);
    }
    function isEmpty(target) {
      return typeof target?.value === "string" ? target.value === "" :
        target?.isContentEditable === true && target.textContent === "";
    }
    function input(event) {
      var surf = surfaceOfTarget(event?.target);
      if (surf === "none") return;
      typingSurface = surf;
      typingSource = detectInputSource();
      lastTypedMs = Math.max(0, Math.round(Date.now()));
      composingTarget = event.target;
      if (!event?.isComposing && !typingComposing && isEmpty(event.target)) {
        clearTimers(); onChange(true); return;
      } else if (event?.isComposing) {
        typingComposing = true;
        composingTarget = event.target || composingTarget;
        clearTimeout(typedTimer);
        typedTimer = typedUntil = 0;
      } else if (typingComposing) {
        clearTimeout(typedTimer);
        typedTimer = typedUntil = 0;
      } else {
        startTypingCooldown();
      }
      onChange();
    }
    function onCompositionStart(event) {
      var surf = surfaceOfTarget(event?.target);
      if (surf === "none") return;
      typingComposing = true;
      composingTarget = event.target || null;
      typingSurface = surf;
      typingSource = detectInputSource();
      lastTypedMs = Math.max(0, Math.round(Date.now()));
      clearTimeout(typedTimer);
      typedTimer = typedUntil = 0;
      onChange();
    }
    function onCompositionUpdate(event) {
      if (!typingComposing) return;
      var surf = surfaceOfTarget(event?.target);
      if (surf !== "none") typingSurface = surf;
      typingSource = detectInputSource();
      lastTypedMs = Math.max(0, Math.round(Date.now()));
      clearTimeout(typedTimer);
      typedTimer = typedUntil = 0;
      onChange();
    }
    function onCompositionEnd(event) {
      var surf = surfaceOfTarget(event?.target);
      if (!typingComposing) return;
      typingComposing = false;
      composingTarget = null;
      if (surf !== "none") typingSurface = surf;
      typingSource = detectInputSource();
      lastTypedMs = Math.max(0, Math.round(Date.now()));
      if (isEmpty(event?.target)) { clearTimers(); onChange(true); return; }
      else startTypingCooldown();
      onChange();
    }
    function handleComposingBlur(event) {
      if (!typingComposing && !typedUntil) return;
      var sameSurf = typingSurface !== "none" && surfaceOfTarget(event?.target) === typingSurface && surfaceOfTarget(event?.relatedTarget) !== typingSurface;
      if (composingTarget && event?.target && event.target !== composingTarget && !sameSurf) return;
      clearTimers();
      onChange(true);
    }
    function onVoiceEvent(next) {
      var detail = next && next.detail !== undefined ? next.detail : next;
      var clean = sanitizeVoice(detail);
      if (clean.active === voiceState.active && clean.stage === voiceState.stage &&
          clean.source === voiceState.source && clean.surface === voiceState.surface) {
        return;
      }
      voiceState = clean;
      onChange();
    }
    function clearTimers() {
      clearTimeout(typedTimer);
      typedTimer = typedUntil = 0;
      typingComposing = false;
      composingTarget = null;
    }
    function deactivateVoice() {
      if (!voiceState.active && voiceState.stage === "idle") return;
      voiceState = { active: false, stage: "idle", source: voiceState.source, surface: voiceState.surface };
    }
    function initEdges() {
      var v = sanitizeVoice(voiceState), t = typingSnapshot();
      lastVoiceEdge = (v.active ? "1" : "0") + "|" + v.stage;
      lastTypingEdge = t.active ? "1" : "0";
    }
    function resetEdges() { lastVoiceEdge = lastTypingEdge = ""; }
    function hasEdge() {
      var v = sanitizeVoice(voiceState), tActive = !!(typingComposing || performance.now() < typedUntil);
      var nextVoiceEdge = (v.active ? "1" : "0") + "|" + v.stage;
      var nextTypingEdge = tActive ? "1" : "0";
      return (!!lastVoiceEdge && nextVoiceEdge !== lastVoiceEdge) ||
        (!!lastTypingEdge && nextTypingEdge !== lastTypingEdge);
    }
    function read(emitEdges, pendingEvents, tokenScope) {
      var voice = sanitizeVoice(voiceState), typing = typingSnapshot();
      var nextVoiceEdge = (voice.active ? "1" : "0") + "|" + voice.stage;
      var nextTypingEdge = typing.active ? "1" : "0";
      if (emitEdges && Array.isArray(pendingEvents)) {
        if (lastVoiceEdge && nextVoiceEdge !== lastVoiceEdge) {
          pendingEvents.push({ kind: "user:voice_activity", token: "user:voice_activity:" + tokenScope + ":" + Math.round(performance.now()), payload: voice });
        }
        if (lastTypingEdge && nextTypingEdge !== lastTypingEdge) {
          pendingEvents.push({ kind: "user:typing_activity", token: "user:typing_activity:" + tokenScope + ":" + Math.round(performance.now()), payload: typing });
        }
      }
      lastVoiceEdge = nextVoiceEdge;
      lastTypingEdge = nextTypingEdge;
      return { voice: voice, typing: typing };
    }
    function isMainComposerTyping() {
      return !!(typingComposing || performance.now() < typedUntil) && typingSurface === "main-composer";
    }
    function attachListeners(listen) {
      if (window.WsVoiceInput?.getVoiceActivity) voiceState = sanitizeVoice(window.WsVoiceInput.getVoiceActivity());
      if (typeof window.WsVoiceInput?.onActivityChange === "function") unsubVoice = window.WsVoiceInput.onActivityChange(onVoiceEvent);
      doc.addEventListener("ws-companion-voice", onVoiceEvent, listen);
      doc.addEventListener("input", input, listen);
      doc.addEventListener("compositionstart", onCompositionStart, listen);
      doc.addEventListener("compositionupdate", onCompositionUpdate, listen);
      doc.addEventListener("compositionend", onCompositionEnd, listen);
      window.addEventListener("ws-companion-voice", onVoiceEvent, listen);
    }
    function detachListeners() {
      clearTimers();
      if (unsubVoice) { unsubVoice(); unsubVoice = null; }
    }
    return {
      read, hasEdge, initEdges, resetEdges, clearTimers, deactivateVoice, isMainComposerTyping,
      handleComposingBlur, attachListeners, detachListeners
    };
  }

  function startCompactInputRelay() {
    // Plain trailing timer cleared in flushOff/dispose (no activity lease here;
    // compact frames may also relay semantic input edges while hidden).
    var timer = 0, last = -Infinity, serialized = "", disposed = false, listened = new AbortController();
    var pending = [];
    var tracker = createRelayInputTracker(queue);
    function publish(force) {
      if (timer) { clearTimeout(timer); timer = 0; }
      if (disposed && !force) return;
      last = performance.now();
      var inputState = tracker.read(true, pending, rid || "compact");
      var payload = { input: inputState, events: pending.splice(0) };
      var next = JSON.stringify(payload.input);
      if (next !== serialized || payload.events.length) shPost("companion-input", payload);
      serialized = next;
    }
    function queue(immediate) {
      if (disposed) return;
      if (immediate === true || tracker.hasEdge()) {
        publish(false);
        return;
      }
      if (!timer) {
        timer = setTimeout(function () {
          timer = 0;
          publish(false);
        }, Math.max(0, 250 - (performance.now() - last)));
      }
    }
    function flushOff() {
      if (timer) { clearTimeout(timer); timer = 0; }
      tracker.clearTimers();
      tracker.deactivateVoice();
      publish(true);
    }
    function onVisibility() {
      if (pageHidden()) flushOff();
    }
    var listen = { signal: listened.signal };
    tracker.attachListeners(listen);
    tracker.initEdges();
    doc.addEventListener("visibilitychange", onVisibility, listen);
    doc.addEventListener("ws-page-visibility", onVisibility, listen);
    doc.addEventListener("focusout", tracker.handleComposingBlur, listen);
    window.addEventListener("pagehide", flushOff, listen);
    return {
      dispose() {
        if (disposed) return;
        disposed = true;
        flushOff();
        listened.abort();
        tracker.detachListeners();
      }
    };
  }

  // A framed view creates its observer only while the outer shell opts in.
  function startCompanionRelay() {
    // Plain trailing timer cleared in dispose() and on hide; not owned by
    // geometryLease. Mutations only mark the semantic state dirty: the DOM is
    // scanned in the coalesced trailing flush (at most 4 Hz while visible) and
    // never while hidden, where `hiddenDirty` defers the flush to wake.
    var timer = 0, last = -Infinity, lastRouteKey = "", hiddenDirty = false;
    var serialized = "", geometryKey = "", geometry = { landmarks: {}, drawerOpen: false, rightColActive: false };
    var semantic = null, geometryJob = null, revealGeneration = 0, askLandmarkElements = [], pendingPointerExit = null;
    var baseline = true, disposed = false, listened = new AbortController();
    var tokens = new Set(), pending = [], agents = new Map(), completed = 0, newest = "", turnError = false, turnCommitted = false;
    var boardInput = boardLatest?.html, parsedBoard, canonicalAsks = null;
    var lastActivity = "", lastRoot = "", lastStreaming = false, failures = 0, previousPermissions = new Set();
    var lastNotifiedSessionId = "";
    var inputTracker = createRelayInputTracker(queue);
    var observer = new MutationObserver(function () { queue(false); });
    var resize = new ResizeObserver(queueGeometry);
    var geometryLease = window.wsActivityLease.register({
      owner: "companion-relay", surface: "context geometry",
      releaseCondition: "page hidden | frame inactive | relay disposed",
      isActive: function () { return !disposed && !pageHidden(); },
      deferSync: true, cancelScheduler: true,
      onActive: queueGeometry,
      onSuspend: function () {
        if (geometryJob) geometryJob.cancel();
        geometryJob = null;
        pendingPointerExit = null;
        geometryLease.setResources({ raf: 0 });
      }
    });
    var activityEvents = { idle: "session.idle", thinking: "session.thinking", tool: "session.tool", replying: "session.replying", typing_user: "user.typing" };
    var terminal = new Set(["idle", "ended", "closed", "done", "failed"]);
    var watched = ["r-board", "bgal", "bcol", "drawer", "r-panels", "r-entries", "r-convlive", "r-tree", "r-head", "composer", "agisland"];
    var rightColHover = false, rightColFocus = false;
    var rightColSelector = "#bgal.bgal, #bcol.bcol, #drawer.drawer.open";
    var companionOverlaySelector = ".ws-companion-hit, .ws-companion-dock, .ws-companion-resize, .ws-companion-crown-resize, .ws-companion-gear, .ws-companion-menu";
    var directCommit = /^(?:mcp__[^\s]+__)?(?:git_commit|git_merge|(?:ws\/)?git\.(?:commit|merge))$/i;
    var shellTool = /^(?:mcp__[^\s]+__)?(?:bash|shell(?:_command)?|exec_command|run_command|terminal)$/i;
    var concreteCommand = /(?:^|[;&|\n])\s*(?:command:\s*)?(?:[A-Z_][A-Z_0-9]*=[^\s;]+\s+)*(?:git\s+(?:commit|merge)|go\s+(?:-C\s+\S+\s+)?test|npm\s+test|pytest|cargo\s+test|(?:npx\s+)?(?:vitest|jest))(?=\s|$)/i;

    function event(kind, key) {
      if (!key) return;
      var token = kind + ":" + rid + ":" + key;
      if (tokens.has(token)) return;
      tokens.add(token);
      if (!baseline) pending.push({ kind: kind, token: token });
    }

    function askId(node) { return node.getAttribute("data-id") || node.id.replace(/^item-/, ""); }
    var resolveBoardInput = null;
    function asks() {
      if (resolveBoardInput) { boardInput = resolveBoardInput(); resolveBoardInput = null; }
      var sent = new Set(q("#r-convlive .sentdata i[data-id]").map(el => el.dataset.id));
      if (boardInput !== parsedBoard) {
        parsedBoard = boardInput;
        if (typeof boardInput === "string") canonicalAsks = q(TL_ASK, frag(boardInput));
        else if (boardInput) {
          canonicalAsks = [].concat(boardInput.before, boardInput.order.map(key => boardInput.topics[key]), boardInput.after)
            .flatMap(node => node.nodeType === 1 ? (node.matches(TL_ASK) ? [node] : []).concat(q(TL_ASK, node)) : []);
        } else canonicalAsks = null;
      }
      var mounted = boardQ(TL_ASK);
      var ids = new Set();
      for (var el of canonicalAsks || mounted) {
        var id = askId(el);
        if (id && !sent.has(id) && !window.wbPill?.isHeld?.(el)) ids.add(id);
      }
      return { ids, mounted: mounted.filter(el => ids.has(askId(el))) };
    }

    function permissionKeys() {
      var keys = new Map();
      q("#r-convlive .permwait, #r-tree .phase.permission, #r-tree .brow.perm").forEach(el => {
        if (el.closest(".ag-source")) return;
        var agent = el.closest(".agent:not(.root), .peer");
        var id = agent?.querySelector(":scope > details > summary [data-reply-id]")?.dataset.replyId || agent?.dataset.peer || rid;
        var time = el.querySelector("time[data-ms]")?.dataset.ms;
        var tool = el.querySelector("code[title], .tool[title]")?.title;
        var args = el.querySelector(".args")?.textContent.trim();
        var detail = time || [tool, args].filter(Boolean).join(":");
        if (!keys.has(id) || (detail && keys.get(id) === id)) keys.set(id, detail ? id + ":" + detail : id);
      });
      if (doc.querySelector("#r-convlive .clive[data-phase]")?.dataset.phase === "permission" && !keys.has(rid)) keys.set(rid, rid);
      // A lazy agents stub (data-perm) stands for the permission rows it leaves out.
      if (doc.querySelector("#r-tree [data-lazy-tree][data-perm]") && !keys.has(rid)) keys.set(rid, rid);
      return keys;
    }

    function agentNodes() {
      var tree = region("tree");
      var hud = tree ? hudReadData(tree) : { roots: [], completed: 0 };
      var children = new Map();
      function walk(nodes) {
        for (var child of nodes) {
          var id = child.replyId || child.id;
          if (id && id !== rid) children.set(id, child);
          if (child.children) walk(child.children);
        }
      }
      walk(hud.roots);
      for (var node of hud.roots) {
        var rootId = node.replyId || node.id;
        if (rootId && node.state === "failed" && agents.get(rootId)?.state !== "failed") {
          event("session.error", "hud:" + rootId + ":" + ++failures);
        }
      }
      // A native row (the harness's own subagent) is done only on its own
      // evidence: its tree row shows it ended with a known end (knownEnd). A
      // row whose observation ended with the outcome unknown, a row that
      // left the tree (the finished-row cap evicts it), and a transition the
      // DOM skipped are never read as a finish, and never spend the
      // completed count's rise.
      var ended = new Set(), unknown = new Set(), native = new Set(), knownEnd = new Set();
      q("#r-tree .agent:not(.root)", doc).forEach(el => {
        if (el.closest(".ag-source")) return;
        var details = el.querySelector(":scope > details[data-key]"), key = details?.dataset.key;
        if (!key) return;
        var id = key.replace(/^agent-/, "");
        var reply = details.querySelector(":scope > summary [data-reply-id]")?.dataset.replyId;
        var label = details.querySelector(":scope > summary .aname")?.title;
        var endUnknown = !!(el.hasAttribute && el.hasAttribute("data-end-unknown"));
        if (endUnknown) unknown.add(reply || id);
        if (el.classList.contains("native")) {
          native.add(reply || id);
          if (!endUnknown && !el.classList.contains("running") && (el.closest(".tgroup.ended") || el.matches(".done, .failed"))) knownEnd.add(reply || id);
        }
        if (!children.has(reply || id) && !children.has(id) && !el.classList.contains("running")) {
          ended.add(reply || id);
          return;
        }
        if (el.closest(".tgroup.ended") || el.matches(".ended, .done, .failed, .closed, .idle")) ended.add(reply || id);
        if (!children.has(reply || id) && !children.has(id)) {
          children.set(reply || id, { id, replyId: reply, label, state: "thinking" });
        }
      });
      var remaining = Math.max(0, hud.completed - completed), running = 0, legacyCount = 0;
      completed = hud.completed;
      var present = new Set();
      children.forEach((node, id) => {
        var previous = agents.get(id) || agents.get(node.id);
        var alive = !terminal.has(node.state) && !ended.has(id);
        var childActive = alive && node.state !== "holding";
        var canonical = previous?.canonical || id;
        var info = previous || { canonical, spawned: baseline, reportedCurrentTurn: false, awaitingReport: false, lastDoneMs: 0, turnStartedMs: 0, doneSeq: 0 };
        var wasActive = info.active, wasAlive = info.alive;
        Object.assign(info, node, { alive, active: childActive, canonical, native: !!(info.native || node.native || native.has(id) || native.has(node.id)) });
        agents.set(id, info);
        if (node.id && id !== node.id) agents.set(node.id, info);
        present.add(canonical);
        if (!terminal.has(node.state)) legacyCount++;
        if (childActive) {
          running++;
          if (!wasActive && !baseline) {
            info.reportedCurrentTurn = false;
            info.awaitingPriorTurn = info.awaitingReport;
            // HUD time is shifted by accumulated work for the displayed timer.
            info.turnStartedMs = node.activeSince > 0 ? node.activeSince + (node.elapsedMs || 0) : Date.now();
          }
          if (!info.spawned) { event("subagent.spawn", canonical); info.spawned = true; }
        } else if (wasAlive && !alive) {
          if (info.native && !knownEnd.has(id) && !knownEnd.has(node.id)) info.awaitingReport = false;
          else if (unknown.has(id) || unknown.has(node.id)) info.awaitingReport = false;
          else {
            // A native finish is in hud.completed too: it is not left over
            // for another row's disappearance.
            if (info.native && remaining > 0) remaining--;
            if ((wasActive && !info.reportedCurrentTurn) || info.awaitingReport) done(info);
          }
        } else if (wasActive && alive) {
          info.awaitingReport = !info.reportedCurrentTurn;
        }
      });
      var disappeared = new Set();
      agents.forEach(info => {
        if (present.has(info.canonical) || disappeared.has(info.canonical) || !info.alive) return;
        if (info.native && (knownEnd.has(info.canonical) || knownEnd.has(info.id))) {
          if (remaining > 0) remaining--;
          if ((info.active && !info.reportedCurrentTurn) || info.awaitingReport) done(info);
          info.alive = info.active = false;
          disappeared.add(info.canonical);
          return;
        }
        if (info.native || unknown.has(info.canonical) || unknown.has(info.id)) {
          info.alive = info.active = info.awaitingReport = false;
          disappeared.add(info.canonical);
          return;
        }
        if (ended.has(info.canonical) || ended.has(info.id) || remaining > 0) {
          if (remaining > 0) remaining--;
          if ((info.active && !info.reportedCurrentTurn) || info.awaitingReport) done(info);
          info.alive = info.active = false;
          disappeared.add(info.canonical);
        }
      });
      return { running, legacyCount };
    }

    function done(info, rowMs, priorTurn) {
      event("subagent.done", info.canonical + ":" + ++info.doneSeq);
      info.lastDoneMs = rowMs || Date.now();
      info.awaitingPriorTurn = false;
      if (!priorTurn) info.reportedCurrentTurn = true;
      if (!priorTurn || info.active || info.reportedCurrentTurn) info.awaitingReport = false;
    }

    function reportDone(info, rowMs) {
      if (rowMs && rowMs < info.lastDoneMs) return;
      if (rowMs && rowMs < info.turnStartedMs) {
        if (info.awaitingPriorTurn && rowMs > info.lastDoneMs) done(info, rowMs, true);
        return;
      }
      // Without a time, a report during a resumed turn could belong to either turn.
      if (!rowMs && info.awaitingPriorTurn) return;
      if (info.active ? !info.reportedCurrentTurn : info.awaitingReport) done(info, rowMs);
    }

    function reportIdentity(row) {
      var source = row.dataset.childId || row.querySelector(".mpeer")?.textContent.trim();
      if (!source) return "";
      var same = agents.get(source);
      if (same) return same.canonical;
      var matches = new Set();
      agents.forEach(info => { if (info.label === source) matches.add(info.canonical); });
      // Old wake entries carry a label. A shared label cannot select a child.
      return matches.size > 1 ? "" : matches.values().next().value || source;
    }

    function celebrate(row) {
      if (row.hasAttribute("data-turn-failed") || row.querySelector(".brow.fail, .au-row.au-fail")) return false;
      if (q("span.tool[title], .au-tool[title]", row).some(tool => directCommit.test(tool.title))) return true;
      // Ignore separators inside a quoted argument, such as a test command
      // mentioned by an echo. Keep the unquoted command preview grammar.
      function passed(text) {
        return concreteCommand.test(text.replace(/"(?:\\.|[^"\\])*"|'[^']*'/g, " argument "));
      }
      if (q(".ba[title]", row).some(args => {
        var tool = args.closest(".bp")?.querySelector("span.tool");
        return shellTool.test(tool?.title || tool?.firstChild?.textContent.trim() || "") && passed(args.title);
      })) return true;
      if (q(".au-args[title]", row).some(args => {
        var tool = args.closest(".au-row")?.querySelector(".au-tool");
        return shellTool.test(tool?.title || tool?.textContent.trim() || "") && passed(args.title);
      })) return true;
      return q(".bp[title]", row).some(batch => batch.title.split("\n").some(line => {
        var match = /^(\S+)\s*(.*)$/.exec(line.trim());
        return match && (directCommit.test(match[1]) || shellTool.test(match[1]) && passed(match[2]));
      }));
    }

    function archived() {
      var rows = entriesBox()?.children || q("#convo [data-entry]");
      var top = newest;
      for (var row of rows) {
        var key = row.dataset.entry;
        if (!key) continue;
        // History prepends must never replay signals.
        if (key <= newest) continue;
        if (key > top) top = key;
        if (row.matches(".mailline.recv.agent-note:not(.fail), .mailline.recv.child-report:not(.fail)")) {
          if (!baseline && row.dataset.wakeCause !== "background_exit") {
            var id = reportIdentity(row), rowMs = Number(row.querySelector("time[data-ms]")?.dataset.ms) || 0;
            var info = agents.get(id);
            if (id && !info) {
              info = { canonical: id, alive: false, active: false, spawned: true, reportedCurrentTurn: false, awaitingReport: false, lastDoneMs: 0, turnStartedMs: 0, doneSeq: 0 };
              agents.set(id, info);
              done(info, rowMs);
            } else if (info) reportDone(info, rowMs);
          }
        } else if (row.matches(".mailline.recv:not(.agent-note):not(.child-report):not(.agent-card), .mail-notification:not([data-board-nudge]):not([data-mail-wake])") || row.matches("article.mail-block") && row.querySelector(":scope > details.mailline.recv")) {
          event("mail.recv", key);
        }
        if (row.matches(".mailline.sent") || row.matches("article.mail-block") && row.querySelector(":scope > details.mailline.sent")) event("mail.send", key);
        if (row.matches(".sysline.compaction:not(.fail)")) event("session.compacted", key);
        if (row.matches(".sysline.notice.fail, .sysline.compaction.fail, .mailline.recv.agent-note.fail")) event("session.error", key);
        if (!turnError && (row.matches(".au-tools") && row.querySelector(".au-row.au-fail") || row.hasAttribute("data-turn-failed"))) {
          event("session.error", key); turnError = true;
        }
        // Per-call rows may leave ENTRY_CAP before their footer arrives.
        // Retain only this turn's evidence, rather than rescanning mounted rows.
        if (row.matches(".au-tools") && celebrate(row)) turnCommitted = true;
        if (row.hasAttribute("data-conv-turn")) {
          var success = !turnError && !row.hasAttribute("data-turn-failed");
          if (success && turnCommitted) event("session.celebrate", key);
          turnError = turnCommitted = false;
        }
      }
      newest = top;
    }

    function activity(wait, legacyRunning) {
      var phase = doc.querySelector("#r-convlive .clive[data-phase]")?.dataset.phase;
      var failed = doc.querySelector("#r-head .tph-chips .chip.fail, #r-tree .agent.root.failed") ||
        phase === "failed" || phase === "error";
      if (failed && !lastRoot) event("session.error", "lead:" + ++failures);
      lastRoot = failed ? "failed" : "";
      var streamingNow = !wait && phase !== "permission" && !failed && (phase === "replying" || phase === "tool" || legacyRunning > 0);
      if (!baseline && !lastStreaming && streamingNow) pending.push({ kind: "session.streaming", token: "session.streaming:" + rid + ":" + Math.round(performance.now()) });
      lastStreaming = streamingNow;
      if (wait || phase === "permission") return "permission";
      if (failed) return "error";
      if ((!phase || phase === "idle" || phase === "thinking") && inputTracker.isMainComposerTyping()) return "typing_user";
      if (phase === "thinking") return "thinking";
      if (phase === "tool") return "tool";
      if (phase === "replying") return "replying";
      return "idle";
    }

    // sessionInactive reads whether the viewed session is no longer live: a
    // history page, a stopped process, or an ended/store-only head chip.
    // Retire-first compaction renders data-process-running="0" while active, so
    // an active compacting marker keeps the session live until rotation ends.
    // The companion then browses her phone instead of typing on the laptop.
    function sessionInactive() {
      if (doc.documentElement?.dataset?.mode === "history") return true;
      var el = doc.querySelector("#r-head .ended-chip, #r-head .nolive, #r-head .tph-id[data-process-running=\"0\"]");
      if (!el || el.getAttribute?.("data-compacting") === "1") return false;
      return !doc.querySelector("#r-head .tph-id[data-compacting=\"1\"], #r-head .phase.compacting");
    }

    function rect(el) {
      var r = el?.getBoundingClientRect();
      if (!r?.width || !r.height || el.closest("[hidden], [inert]") ||
          r.bottom <= 0 || r.right <= 0 || r.top >= innerHeight || r.left >= innerWidth) return null;
      return { x: Math.round(r.left), y: Math.round(r.top), width: Math.round(r.width), height: Math.round(r.height) };
    }

    function visibleRect(el) {
      var r = rect(el);
      if (!r) return null;
      if (window.getComputedStyle(el).visibility === "hidden") return null;
      return r;
    }

    function collect() {
      var route = rid ? "session" : doc.body.classList.contains("tk-paged") ? "tracker" : "home";
      var payload = window.WsShell.companionContext(route);
      if (rid) {
        // Cached and reconnecting pages can still have pending region swaps.
        // Read their current context silently until the first render is applied.
        var open = asks(), permissions = permissionKeys(), children = agentNodes();
        askLandmarkElements = open.mounted;
        open.ids.forEach(id => {
          var token = "ask:" + rid + ":" + id;
          if (!tokens.has(token)) { tokens.add(token); if (!baseline) pending.push({ kind: "ask.open", token, rid }); }
        });
        permissions.forEach((key, owner) => {
          if (!baseline && !previousPermissions.has(owner)) pending.push({ kind: "ask.open", token: "perm:" + owner, rid: owner });
        });
        previousPermissions = new Set(permissions.keys());
        archived();
        var count = Number(doc.querySelector("#r-convlive .clive")?.dataset.subdeep) || 0;
        var act = activity(permissions.size > 0, Math.max(children.legacyCount, count));
        var kind = activityEvents[act];
        if (!baseline && kind && act !== lastActivity) pending.push({ kind, token: kind + ":" + rid + ":" + Math.round(performance.now()) });
        lastActivity = act;
        payload.sessionId = rid;
        payload.harness = lead.st?.backend || doc.querySelector("#r-head .tph-id[data-h]")?.dataset.h || "";
        payload.model = lead.st?.model || doc.querySelector("#r-head [data-companion-model]")?.dataset.companionModel || "";
        payload.activity = act;
        payload.openAskCount = open.ids.size + permissions.size;
        payload.runningSubagents = children.running;
        payload.sessionInactive = sessionInactive();
      }
      payload.input = inputTracker.read(!baseline, pending, rid || route);
      return payload;
    }

    // Called only from the shared read phase. Scroll never scans semantic
    // state or serializes context: the bounded scalar key covers every field
    // this snapshot owns, including landmark removal and hover/focus changes.
    function refreshGeometry() {
      geometryJob = null;
      geometryLease.setResources({ raf: 0 });
      if (!geometryLease.isActive() || disposed) return;
      if (pendingPointerExit) {
        if (!parentPointerInCompanion(pendingPointerExit)) rightColHover = false;
        pendingPointerExit = null;
      }
      var payload = { landmarks: {} };
      if (rid) {
        var composer = rect($("composer"));
        var ask = askLandmarkElements.map(rect).find(Boolean);
        var hud = rect($("agisland"));
        if (composer) payload.landmarks["composer-top"] = composer;
        if (ask) payload.landmarks["whiteboard-ask"] = ask;
        if (hud) payload.landmarks["hud-roster"] = hud;
      }
      var drawerEl = $("drawer");
      var drawerRect = drawerEl?.classList?.contains?.("open") ? visibleRect(drawerEl) : null;
      var rightCol = visibleRect($("bgal")) || visibleRect($("bcol")) || drawerRect;
      if (rightCol) payload.landmarks["right-col"] = rightCol;
      payload.drawerOpen = !!drawerRect;
      payload.rightColActive = !!(rightColHover || rightColFocus);
      var parts = [payload.drawerOpen, payload.rightColActive];
      Object.keys(payload.landmarks).forEach(function (name) {
        var r = payload.landmarks[name];
        parts.push(name, r.x, r.y, r.width, r.height);
      });
      var next = parts.join("|");
      if (next === geometryKey) return;
      geometryKey = next;
      geometry = payload;
      if (semantic) shPost("companion-context", { ...semantic, ...geometry, events: [] });
    }

    function queueGeometry() {
      if (disposed || !geometryLease.isActive() || geometryJob) return;
      geometryJob = wsReadPhase(refreshGeometry, { owner: "companion-relay", key: "context" });
      geometryLease.setResources({ raf: 1 });
    }

    function notifyParentSessionSwitch(payload) {
      if (disposed || !rid || rid === lastNotifiedSessionId) return;
      lastNotifiedSessionId = rid;
      try {
        var parentWin = window.parent;
        if (parentWin && parentWin !== window && typeof parentWin.WsCompanion?.onSessionSwitch === "function") {
          parentWin.WsCompanion.onSessionSwitch(rid, {
            harness: payload?.harness || "",
            model: payload?.model || "",
            source: "relay"
          });
        }
      } catch (_) { /* Cross-origin or detached parent. */ }
    }

    function publish() {
      if (timer) { clearTimeout(timer); timer = 0; }
      if (disposed) return;
      last = performance.now();
      hiddenDirty = false;
      var payload = collect(), next = JSON.stringify(payload);
      lastRouteKey = routeKey();
      notifyParentSessionSwitch(payload);
      payload.events = pending.splice(0);
      semantic = { ...payload, events: [] };
      if (next !== serialized || payload.events.length) shPost("companion-context", { ...payload, ...geometry });
      serialized = next;
    }

    // O(1) route identity; every other semantic field (asks, permissions,
    // phase, failures) is derived by collect() in the coalesced flush.
    function routeKey() {
      if (baseline) return "baseline";
      return (rid ? "session" : doc.body.classList.contains("tk-paged") ? "tracker" : "home") + "\n" + (rid || "");
    }

    // Called per mutation batch, keystroke and change event: only O(1) edge
    // signals publish synchronously, so bursts never scan the DOM at
    // mutation rate (frontend-authoring.md §4) and hidden documents do no
    // recurring work (§5).
    function queue(immediate) {
      if (disposed) return;
      if (immediate === true || pending.length || inputTracker.hasEdge() || !lastRouteKey || routeKey() !== lastRouteKey) {
        publish();
        queueGeometry();
        return;
      }
      if (pageHidden()) {
        hiddenDirty = true;
        return;
      }
      if (!timer) {
        timer = setTimeout(function () {
          timer = 0;
          publish();
        }, Math.max(0, 250 - (performance.now() - last)));
      }
      queueGeometry();
    }

    function scheduleReveal() {
      var generation = ++revealGeneration;
      queueMicrotask(function () {
        if (disposed || generation !== revealGeneration) return;
        reconcile(true);
      });
    }

    function reconcile(ready) {
      if (disposed) return;
      revealGeneration++;
      if (!ready) {
        baseline = true;
        pending.length = 0;
        queue(true);
        return;
      }
      if (!baseline) { queue(false); return; }
      // Complete the baseline from the reconciled render before observing
      // subsequent DOM mutations. Drop pre-reconciliation transient UI.
      tokens.clear();
      agents.clear();
      completed = 0;
      newest = "";
      turnError = turnCommitted = false;
      lastRoot = lastActivity = "";
      inputTracker.resetEdges();
      lastStreaming = false;
      previousPermissions.clear();
      collect();
      baseline = false;
      queue(true);
    }

    function visible() {
      if (disposed) return;
      geometryLease.sync("page-visibility");
      if (pageHidden()) {
        // Hand an armed trailing flush to wake instead of scanning while hidden.
        if (timer) { clearTimeout(timer); timer = 0; hiddenDirty = true; }
        return;
      }
      showRegions();
      if (semantic || hiddenDirty) publish();
    }

    function inRightCol(target) {
      return !!(target && typeof target.closest === "function" && target.closest(rightColSelector));
    }

    function inCompanionOverlay(target) {
      return !!(target && typeof target.closest === "function" && target.closest(companionOverlaySelector));
    }

    function parentPointerInCompanion(e) {
      try {
        var parentWin = window.parent;
        if (!parentWin || parentWin === window) return false;
        var parentDoc = parentWin.document;
        if (!parentDoc) return false;
        if (parentDoc.querySelector?.('.ws-companion[data-hover="1"]')) return true;
        var frameEl = window.frameElement;
        if (frameEl && typeof parentDoc.elementFromPoint === "function" &&
            Number.isFinite(e?.clientX) && Number.isFinite(e?.clientY)) {
          var r = frameEl.getBoundingClientRect();
          var hit = parentDoc.elementFromPoint(r.left + e.clientX, r.top + e.clientY);
          return inCompanionOverlay(hit);
        }
      } catch (_) { /* Cross-origin or detached parent. */ }
      return false;
    }

    function setRightColHover(next) {
      if (rightColHover === next) return;
      rightColHover = next;
      queueGeometry();
    }

    function setRightColFocus(next) {
      if (rightColFocus === next) return;
      rightColFocus = next;
      queueGeometry();
    }

    function handleRightColPointer(e) {
      pendingPointerExit = null;
      if (inCompanionOverlay(e?.target)) return;
      setRightColHover(inRightCol(e?.target));
    }

    var listen = { signal: listened.signal };
    inputTracker.attachListeners(listen);
    doc.addEventListener("visibilitychange", visible, listen);
    doc.addEventListener("ws-page-visibility", visible, listen);
    doc.addEventListener("change", function () { queue(false); }, listen);
    geometryLease.addListener(doc, "scroll", queueGeometry, { passive: true, capture: true });
    geometryLease.addListener(doc, "pointerover", handleRightColPointer, { passive: true });
    geometryLease.addListener(doc, "pointermove", handleRightColPointer, { passive: true });
    geometryLease.addListener(doc.documentElement, "pointerleave", function (e) {
      pendingPointerExit = { clientX: e.clientX, clientY: e.clientY };
      queueGeometry();
    }, { passive: true });
    geometryLease.addListener(doc, "focusin", function (e) { setRightColFocus(inRightCol(e.target)); });
    geometryLease.addListener(doc, "focusout", function (e) { setRightColFocus(inRightCol(e.relatedTarget)); });
    doc.addEventListener("focusout", inputTracker.handleComposingBlur, listen);
    geometryLease.addListener(window, "resize", queueGeometry);
    // Semantic mutations are event-driven notifications, independent of the
    // visibility lease. Only geometry producers are suspended while hidden.
    observer.observe(doc.body, { attributes: true, attributeFilter: ["class"] });
    for (var id of watched) {
      var el = $(id);
      if (!el) continue;
      observer.observe(el, { subtree: true, childList: true, attributes: true, characterData: true,
        attributeFilter: ["class", "hidden", "data-phase", "data-assumed", "open", "data-companion-model"] });
      geometryLease.observe(resize, el);
    }
    visible();
    showRegions();
    if (!rid || companionStreamReady) scheduleReveal();
    else queue(true);
    return {
      reconcile,
      board(input, resolve) {
        // The rendered board can intentionally hold a new topic in place.
        // Count asks from the reconciled stream and use DOM only for geometry.
        boardInput = input;
        resolveBoardInput = resolve || null;
        var generation = revealGeneration;
        queueMicrotask(function () {
          if (!disposed && generation === revealGeneration) queue(false);
        });
      },
      dispose() {
        disposed = true;
        if (timer) { clearTimeout(timer); timer = 0; }
        listened.abort();
        observer.disconnect();
        geometryLease.dispose();
        revealGeneration++;
        inputTracker.detachListeners();
      }
    };
  }
  syncCompactInputRelay();
