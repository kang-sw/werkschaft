(function (C) {
  "use strict";

  // ============================================================================
  // Companion Stage Signals, Director Commands, Phone/Mood/Speech, Beats & Gaze
  // ============================================================================

  const { clamp, mix } = C;
  const landmarks = ["composer-top", "whiteboard-ask", "hud-roster"];
  const RAIL_MIN_WIDTH = 1600;
  const VRM_BREAKOUT_FPS = 60;
  const VRM_ACTIVE_FPS = 30;
  const VRM_IDLE_FPS = 6;
  const VRM_IDLE_AFTER_MS = 90000;
  const VRM_SPLITTER_TRIM_PX = 4;
  const railRowSelector = ".rs[data-rid]";
  // A new-ask source pill stays this long; an approval's stays while pending.
  const ALERT_LINGER_MS = 9000;
  const INPUT_SOURCES = new Set(["browser", "desktop", "none"]);
  const INPUT_SURFACES = new Set(["main-composer", "companion-messenger", "whiteboard", "none"]);
  const VOICE_STAGES = new Set(["idle", "recording", "transcribing", "refining"]);
  const BRAIN_PHASES = new Set(["working", "waiting_subagent", "bg_job", "idle"]);
  const BRAIN_COUNT_MAX = 9999;

  function clampBrainCount(val) {
    const n = Number(val);
    if (!Number.isFinite(n) || n <= 0) return 0;
    return Math.min(BRAIN_COUNT_MAX, Math.floor(n));
  }

  function normalizeBrain(raw) {
    if (!raw || typeof raw !== "object") {
      return { phase: "idle", runningSubagents: 0, runningExecJobs: 0 };
    }
    const phaseRaw = typeof raw.phase === "string" ? raw.phase : raw.next;
    const phase = typeof phaseRaw === "string" && BRAIN_PHASES.has(phaseRaw.trim().toLowerCase())
      ? phaseRaw.trim().toLowerCase()
      : "idle";
    return {
      phase,
      runningSubagents: clampBrainCount(raw.runningSubagents),
      runningExecJobs: clampBrainCount(raw.runningExecJobs)
    };
  }

  function sanitizeInputSignalPayload(kind, raw) {
    if (!raw || typeof raw !== "object") return undefined;
    if (kind !== "user:voice_activity" && kind !== "user:typing_activity") return undefined;
    const out = {
      active: !!raw.active,
      source: INPUT_SOURCES.has(raw.source) ? raw.source : "none",
      surface: INPUT_SURFACES.has(raw.surface) ? raw.surface : "none"
    };
    if (kind === "user:voice_activity") {
      const stage = VOICE_STAGES.has(raw.stage) ? raw.stage : "idle";
      out.stage = out.active && stage !== "idle" ? stage : "idle";
      if (out.stage === "idle") out.active = false;
    } else {
      const n = Number(raw.lastTypedMs);
      out.lastTypedMs = Number.isFinite(n) && n >= 0 ? Math.min(Math.floor(n), Number.MAX_SAFE_INTEGER) : 0;
    }
    return out;
  }

  function tOr(key, fallback) {
    if (typeof window.wsT === "function") {
      const val = window.wsT(key);
      if (val && val !== key) return val;
    }
    return fallback;
  }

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
    // Rail rows (by reply-id) whose session is no longer live.
    let inactiveRids = new Set();
    let seen = false;

    function read(fragment, activeRid, baseline) {
      // WsRail snapshots carry the same facts as DOM rows; parent follows
      // the current shell slot, while title is the pristine row's raw text.
      const nodes = Array.isArray(fragment.rows) ? fragment.rows : Array.from(fragment.querySelectorAll(railRowSelector), row => ({
        rid: row.dataset.rid, inactive: row.matches(".ended, .stopped, .archived"),
        ended: row.matches(".ended, .stopped"), ap: row.hasAttribute("data-ap"),
        parent: row.closest(".rkids")?.dataset.parent, busy: row.dataset.busy === "1",
        top: !row.hasAttribute("data-g"), active: row.dataset.active === "1",
        kap: !!row.querySelector(".kap"), err: !!row.querySelector(".hb.err"),
        asks: row.dataset.asks === undefined ? null : row.dataset.asks, title: row
      })), next = new Map();
      const childApprovals = new Set();
      inactiveRids = new Set();
      for (const row of nodes) {
        if (row.rid && row.inactive) inactiveRids.add(row.rid);
        if (!row.ended && row.ap) {
          if (row.parent) childApprovals.add(row.parent);
        }
      }
      let winner = null;
      // An ask.open winner carries its source for the alert pill: the row's
      // human label and why (approval or a new ask).
      function offer(id, kind, priority, order, token, row, reason) {
        const active = id === activeRid;
        const rank = priority * 4 + (active ? 2 : 0) + order;
        if (winner && rank <= winner.rank) return;
        winner = { rid: id, kind, token, rank, source: "rail" };
        if (reason) Object.assign(winner, { reason, title: C.alertSource?.rowTitle?.(row.title, id) ?? id });
      }
      for (const row of nodes) {
        const id = row.rid;
        if (!id || next.has(id) || row.ended) continue;
        const previous = rows.get(id), busy = row.busy, top = row.top;
        const working = row.active;
        // Match rail notices: keep the session's own work marked until its busy span ends.
        const active = busy && (working || !!(previous?.busy && previous.active));
        const approval = row.ap || top && !childApprovals.has(id) && row.kap;
        const failure = row.err;
        const asks = row.asks === null ? null : new Set(row.asks.trim().split(/\s+/).filter(Boolean));
        next.set(id, { busy, active, working, top, approval, failure, asks });
        if (baseline) continue;
        if (failure && !previous?.failure) offer(id, "session.error", 70, 0);
        if (approval && !previous?.approval) offer(id, "ask.open", 65, 1, "perm:" + id, row, "approval");
        if (asks && previous?.asks) {
          for (const ask of asks) {
            if (!previous.asks.has(ask)) offer(id, "ask.open", 65, 0, "ask:" + id + ":" + ask, row, "ask");
          }
        }
        if (id !== activeRid && top && previous?.top && previous.busy && previous.active && !busy && !approval && !failure) {
          offer(id, "global.session_done", 52, 0);
        }
      }
      rows = next;
      seen = true;
      return winner;
    }

    // posture: an inactive viewed session (sessionInactive) keeps its own calm
    // posture; background working rows no longer pull her onto the laptop,
    // while approvals and failures still take over.
    function posture(activeRid, activity, sessionInactive) {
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
      if (activity === "idle" && working && !sessionInactive) return { activity: "tool", rid: "" };
      return { activity, rid: "" };
    }
    // pending reports whether the row still waits on an approval.
    function pending(id) { return !!rows.get(id)?.approval; }
    // inactive reports whether the rail marks session id ended, stopped or
    // archived.
    function inactive(id) { return !!id && inactiveRids.has(id); }
    // counts is the rail's authoritative open-ask and approval tally for the
    // state-machine context; null until the first read.
    function counts() {
      if (!seen) return null;
      let openAsks = 0, pendingApprovals = 0;
      for (const row of rows.values()) {
        openAsks += row.asks ? row.asks.size : 0;
        if (row.approval) pendingApprovals++;
      }
      return { openAsks, pendingApprovals };
    }
    return { read, posture, pending, inactive, counts };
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

  // signalKeyedGate: Brain SSE and the viewed-session relay can both report one
  // drone/mail event when Brain is the viewed session. The shared
  // kind:rid:key token fires once. Mail keys are unique ring entries; a relay
  // subagent.done drops its ":<n>" counter and subagent events only collapse
  // inside a short window.
  function signalKeyedGate() {
    const seen = new Map();
    return {
      duplicate(signal, now) {
        const kind = signal.kind;
        const mail = kind === "mail.send" || kind === "mail.recv";
        if (!mail && !kind.startsWith("subagent.")) return false;
        if (typeof signal.token !== "string" || !signal.token) return false;
        const token = kind === "subagent.done" && signal.source === "frame" ? signal.token.replace(/:\d+$/, "") : signal.token;
        const prior = seen.get(token);
        // Same-source repeats are distinct events (a resumed turn finishing
        // again); only a cross-source echo collapses. Mail keys are unique.
        if (prior !== undefined && (mail || prior.source !== signal.source && now - prior.at < 10000)) return true;
        seen.set(token, { at: now, source: signal.source });
        if (seen.size > 128) seen.delete(seen.keys().next().value);
        return false;
      }
    };
  }

  // The unread pop's count text (1..9, then 9+) and its arrival-pulse span:
  // two 1.5s ring cycles.
  function unreadText(n) { return n > 9 ? "9+" : (n > 0 ? String(n) : ""); }
  const UNREAD_ARRIVE_MS = 3100;

  function create(S, deps) {
    const taps = [];
    let lastKnockModel;
    let unreadKnown = false, arriveTimer = 0, arriveWriteJob = null, readInFlight = false, readAgain = false;
    const railRectCache = new Map();
    let railReadJob = null, railReadId = "", fxReadJob = null;

    function setMood(mood) {
      if (!C.record(mood)) return null;
      S.latestMood = mood;
      return S.rig?.setMood?.(mood) ?? null;
    }

    function replayPhoneToRig() {
      if (!S.rig) return;
      if (S.latestMood) S.rig.setMood?.(S.latestMood);
      if (S.latestPhoneSnap && !C.reflex?.suppressPhoneSnapshot?.(S.latestPhoneSnap)) S.rig.setPhoneState?.(S.latestPhoneSnap);
      if (S.pendingPhoneGesture) {
        const g = S.pendingPhoneGesture;
        S.pendingPhoneGesture = "";
        S.rig.triggerGesture?.(g);
      }
    }

    // Phone interaction counts as presence for the idle-event cadence.
    function phoneWake() {
      if (!S || !Number.isFinite(S.now)) return;
      S.lastBusy = S.now;
      S.nextIdle = S.now + 45000;
    }

    function knockBody(fxX, fxY) {
      if (lastKnockModel !== S.model) {
        taps.length = 0;
        lastKnockModel = S.model;
      }
      const res = C.vrmActuators.classifyKnock({ nowMs: S.now, taps,
        asleep: S.mixerState?.expression === "idle_doze" });
      const rect = S.hit.getBoundingClientRect?.();
      const knock = { ...res };
      if (rect?.width > 0 && rect?.height > 0 && Number.isFinite(fxX) && Number.isFinite(fxY)) {
        knock.dirX = clamp(2 * (fxX - rect.left) / rect.width - 1, -1, 1);
        knock.dirY = clamp(2 * (fxY - rect.top) / rect.height - 1, -1, 1);
      }
      S.lastBusy = S.now;
      S.nextIdle = S.now + 45000;
      C.stateMachine?.reportMetadata?.({ pointer: { hover: "stage", action: "poke", knock } });
      const label = res.kind === "wakeup_jolt"
        ? tOr("js.companion.knock.wakeup", "화들짝!")
        : res?.kind === "annoyed_tap"
          ? tOr("js.companion.knock.annoyed", "콕!")
          : tOr("js.companion.knock.cue", "톡톡");
      spawnKnockFx(rect, fxX, fxY, label, res.kind === "wakeup_jolt");
      // The knock route admits a local or LAN-token viewer: a viewer the Brain
      // refused, or a daemon that already answered 401/403/404, skips it.
      if (typeof fetch === "function" && !S.knockRefused && !window.WsCompanionMessenger?.isBrainDenied?.()) {
        fetch("/api/companion/knock", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(res)
        }).then(r => {
          if (r && (r.status === 401 || r.status === 403 || r.status === 404)) S.knockRefused = true;
        }).catch(() => {});
      }
    }

    function spawnKnockFx(rect, clientX, clientY, label, wake) {
      if (!S.knockFxLayer) return;
      const relX = rect && Number.isFinite(clientX)
        ? clamp(clientX - rect.left, 18, Math.max(18, (rect.width || S.size) - 18))
        : Math.round((rect?.width || S.size) * 0.5);
      const relY = rect && Number.isFinite(clientY)
        ? clamp(clientY - rect.top, 22, Math.max(22, (rect.height || S.vrmHeight) - 22))
        : Math.round((rect?.height || S.vrmHeight) * 0.42);
      const r1 = S.doc.createElement("span");
      r1.className = wake ? "ws-knock-ring is-wake" : "ws-knock-ring";
      r1.style.left = relX + "px";
      r1.style.top = relY + "px";
      const r2 = wake ? S.doc.createElement("span") : null;
      if (r2) {
        r2.className = "ws-knock-ring ring-2 is-wake";
        r2.style.left = r1.style.left;
        r2.style.top = r1.style.top;
      }
      const word = S.doc.createElement("span");
      word.className = wake ? "ws-knock-word is-wake" : "ws-knock-word";
      word.textContent = label;
      word.style.left = relX + "px";
      word.style.top = Math.max(18, relY - 8) + "px";
      S.knockFxLayer.append(...(r2 ? [r1, r2, word] : [r1, word]));
      const tid = setTimeout(() => {
        S.knockTimers.delete(tid);
        S.accountFrames?.();
        r1.remove?.();
        r2?.remove?.();
        word.remove?.();
      }, 840);
      S.knockTimers.add(tid);
      S.accountFrames?.();
    }

    // syncUnread shows one count on the laptop-side pop (docked body) and the
    // fallback narrow entry. A daemon whose rail stream sends
    // companion-brain-unread owns the count; an older daemon never sends it,
    // so its legacy phone unreadClient stands in.
    function syncUnread() {
      const raw = S.brainUnread ? S.brainUnread.unread : (S.latestPhoneSnap?.unreadClient || 0);
      const n = Number.isFinite(raw) ? Math.max(0, Math.floor(raw)) : 0;
      const prev = S.unreadCount;
      S.unreadCount = n;
      const text = unreadText(n);
      const flag = n > 0 ? "1" : "0";
      S.character.dataset.unread = flag;
      if (S.narrowBadge) {
        S.narrowBadge.hidden = n <= 0;
        S.narrowBadge.textContent = text;
      }
      if (S.narrowBtn) S.narrowBtn.dataset.unread = flag;
      if (n > 0 && n !== prev && S.unreadPop) {
        const tip = tOr("js.companion.messenger.unread_pop", "{0} unread companion messages").replace("{0}", String(n));
        S.unreadPopNum.textContent = text;
        S.unreadPopTip.textContent = tip;
        S.unreadPop.setAttribute("aria-label", tip + " (" + tOr("js.companion.messenger.body_open", "Open messenger") + ")");
        if (n > prev && unreadKnown) unreadArrive();
      }
      unreadKnown = true;
      C.stateMachine?.reportMetadata?.({ messenger: { unreadCount: n } });
      deps.syncUnreadPop?.();
    }

    function scheduleArriveClass(pop, adding) {
      if (typeof window.wsWritePhase !== "function") {
        if (adding) {
          pop.classList.remove("is-arriving");
          pop.classList.add("is-arriving");
        } else {
          pop.classList.remove("is-arriving");
        }
        return;
      }
      arriveWriteJob?.cancel?.();
      if (!adding) {
        arriveWriteJob = window.wsWritePhase(() => {
          arriveWriteJob = null;
          if (S.cancel?.signal?.aborted) return;
          pop.classList.remove("is-arriving");
        }, { owner: "companion-stage", key: "unread-arrive" });
        return;
      }
      const restart = pop.classList.contains("is-arriving");
      arriveWriteJob = window.wsWritePhase(() => {
        arriveWriteJob = null;
        if (S.cancel?.signal?.aborted) return;
        if (!restart) {
          pop.classList.add("is-arriving");
          return;
        }
        pop.classList.remove("is-arriving");
        // Queue the re-add onto the next frame's write phase so the browser
        // restarts the CSS ring animation without a synchronous offsetWidth read.
        arriveWriteJob = window.wsWritePhase(() => {
          arriveWriteJob = null;
          if (S.cancel?.signal?.aborted) return;
          pop.classList.add("is-arriving");
        }, { owner: "companion-stage", key: "unread-arrive" });
      }, { owner: "companion-stage", key: "unread-arrive" });
    }

    // A rise in the count replays the two-cycle arrival pulse (CSS skips it
    // under prefers-reduced-motion). The class drops once the ring is done, so
    // the pop re-showing after a hide (roam, a resize) does not pulse again.
    function unreadArrive() {
      const pop = S.unreadPop;
      if (!pop || S.doc.hidden || S.characterHidden || (S.stageLease && !S.stageLease.isActive())) return;
      scheduleArriveClass(pop, true);
      if (arriveTimer) { clearTimeout(arriveTimer); S.knockTimers.delete(arriveTimer); }
      const tid = setTimeout(() => {
        S.knockTimers.delete(tid);
        S.accountFrames?.();
        if (arriveTimer === tid) arriveTimer = 0;
        scheduleArriveClass(pop, false);
      }, UNREAD_ARRIVE_MS);
      arriveTimer = tid;
      S.knockTimers.add(tid);
      S.accountFrames?.();
    }

    function readingNow() {
      return !!window.WsCompanionMessenger?.isOpen?.() && (S.doc?.visibilityState || "visible") === "visible";
    }

    // brainUnread applies a companion-brain-unread payload (rail event or
    // mark-read answer). Within one daemon epoch a lower seq is stale. A reply
    // landing while the owner has the messenger open on a visible page is read
    // at once, so the pop never flashes over the conversation being read.
    function brainUnread(payload) {
      if (!C.record(payload)) return;
      const prev = S.brainUnread, epoch = typeof payload.epoch === "string" ? payload.epoch : "";
      const seq = Number(payload.seq) || 0;
      if (prev && prev.epoch === epoch && seq < prev.seq) return;
      const unread = Number(payload.unread);
      S.brainUnread = {
        epoch,
        seq,
        replyId: typeof payload.replyId === "string" ? payload.replyId : "",
        unread: Number.isFinite(unread) ? Math.max(0, Math.floor(unread)) : 0
      };
      syncUnread();
      if (S.brainUnread.unread > 0 && readingNow()) markBrainRead();
    }

    // markBrainRead zeroes the daemon's in-RAM Brain count. The pop hides at
    // once; the answer (and the rail event every tab gets) carries the truth.
    // A refused, missing (older daemon) or failed route changes nothing more.
    function markBrainRead() {
      const st = S.brainUnread;
      if (!st || st.unread <= 0) return;
      if (readInFlight) { readAgain = true; return; }
      const f = typeof fetch === "function" ? fetch : null;
      if (!f) return;
      readInFlight = true;
      S.brainUnread = { ...st, unread: 0 };
      syncUnread();
      Promise.resolve()
        .then(() => f("/api/companion/brain/read", {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ replyId: st.replyId })
        }))
        .then(res => (res && res.ok ? res.json() : null))
        .then(data => { if (data) brainUnread(data); })
        .catch(() => { /* best effort */ })
        .finally(() => {
          readInFlight = false;
          if (readAgain) {
            readAgain = false;
            if (readingNow()) markBrainRead();
          }
        });
    }

    if (typeof S.doc?.addEventListener === "function") {
      S.doc.addEventListener("visibilitychange", () => {
        if (readingNow()) markBrainRead();
      }, S.options);
    }

    function phoneState(snap) {
      if (!C.record(snap)) return;
      // Monotonic seq guard: a late HTTP /thread or /mark-read answer carrying
      // an older phone_active snapshot never overwrites a newer putdown/idle.
      if (!phoneSnapNewer(S.latestPhoneSnap, snap)) return;
      S.latestPhoneSnap = snap;
      if (snap.state === "phone_active") phoneWake();
      if (C.record(snap.mood)) S.latestMood = snap.mood;
      syncUnread();
      if (S.rig?.setPhoneState && !C.reflex?.suppressPhoneSnapshot?.(snap)) {
        S.rig.setPhoneState(snap);
      } else if (!S.rig && S.pendingPhoneGesture) {
        // A newer authoritative phone snapshot supersedes a phone gesture
        // buffered while no rig was mounted.
        S.pendingPhoneGesture = "";
      }
      if (deps.isVrm() && S.vrmRailVisible && (snap.state === "phone_active" || (snap.unreadAgent || 0) > 0 || snap.phoneFaceDown)) {
        deps.markVrmActivity();
        deps.schedule();
      }
    }

    function clearDialogue() {
      if (!S.quipUntil) return;
      S.quipUntil = 0;
      S.pendingQuip = "";
      S.quipCtrl?.hide?.();
      S.rig?.stopSpeech?.();
    }

    function speak(text, ttl) {
      if (S.characterHidden || !text || !S.rig || !S.vrmRailVisible || S.doc.hidden || S.rig.isContextLost?.()) return false;
      const durationMs = Math.min(ttl, C.vrmSpeech?.estimateDurationMs?.(text) || ttl);
      S.quipUntil = performance.now() + durationMs;
      S.pendingQuip = text;
      S.rig.startSpeech?.(text, { durationMs, mouthOnly: true });
      return true;
    }

    // Wildcard commands target the active shell companion.
    function command(payload) {
      if (!C.record(payload)) return false;
      if (payload.sessionId !== "*" && (!S.activeRid || payload.sessionId !== S.activeRid)) return false;
      if (C.reflex?.admitCommand(payload) === false) return false;
      const hasMood = C.record(payload.mood);
      if (hasMood) setMood(payload.mood);
      const directed = C.directedCommand(payload, S.model, S.runner);
      const popped = !!directed?.pop && !S.characterHidden && S.vrmRailVisible && !S.doc.hidden && !!S.rig?.pop?.(directed.pop);
      const spoken = speak(directed?.quip, directed?.ttl);
      const gesture = typeof payload.gesture === "string" ? payload.gesture.trim().toLowerCase() : "";
      const visual = (directed?.beats.length || gesture) && S.runner.acceptsDirect();
      if (visual) {
        C.reflex?.applyCommand(payload);
        if (gesture === "phone_pickup" || gesture === "phone_typing") phoneWake();
        if (!S.rig) {
          if (gesture.startsWith("phone_")) {
            S.pendingPhoneGesture = gesture;
            return true;
          }
          return hasMood;
        }
        if (directed?.beats.length) {
          S.runner.direct(directed.beats, S.now, directed.ttl, directed.id, directed.partial);
        }
        if (gesture) S.rig.triggerGesture?.(gesture);
        const breakoutClip = !C.stateMachine?.isUpdateActive?.() || directed?.beats.some(beat => C.clipV2?.hasDirectedClip?.(S.model, beat));
        if (directed?.breakout && breakoutClip && !S.characterHidden && deps.isVrm() && S.vrmRailVisible && !S.doc.hidden && !deps.isModalDimActive()) {
          S.rig.triggerBreakout?.(directed.breakout, {
            target: directed.breakoutTarget,
            reason: "directed-" + directed.breakout,
            duration: Number.isFinite(payload.ttl_ms) && payload.ttl_ms > 0 ? directed.ttl / 1000 : undefined
          });
        }
      }
      if (!visual && !spoken && !hasMood && !popped) return false;
      deps.markVrmActivity();
      deps.schedule();
      return true;
    }

    // sessionInactive: the viewed session is no longer live, by its frame's
    // own report or by its rail row. Home, tracker and settings views never
    // are (the stage's initial "home" context only stands in until the
    // viewed session's frame reports).
    function sessionInactive() {
      const rk = S.state?.routeKind;
      if (!S.activeRid || rk === "settings" || rk === "tracker") return false;
      return S.state.sessionInactive === true || !!S.railEvents.inactive?.(S.activeRid);
    }

    function updatePosture() {
      S.sessionInactive = sessionInactive();
      const next = S.railEvents.posture(S.activeRid, S.state.activity, S.sessionInactive);
      if (next.activity !== S.posture.activity) { S.lastBusy = S.now; S.nextIdle = S.now + 45000; }
      S.posture = next;
    }

    function fire(kind, signal) {
      S.guards.routeKind = S.state.routeKind;
      S.guards.pose = S.view?.pose || "stand";
      S.guards.idleMs = S.posture.activity === "idle" ? S.now - S.lastBusy : 0;
      S.runner.fire(kind, S.now, S.guards, signal);
      if (kind.startsWith("user.") || ((kind === "user:voice_activity" || kind === "user:typing_activity") && signal?.payload?.active === true)) {
        S.lastBusy = S.now;
        S.nextIdle = S.now + 45000;
      }
    }

    const keyedGate = signalKeyedGate();

    function receiveSignal(signal) {
      if (signal && (signal.kind === "brain.state" || signal.kind === "brain:phase")) {
        const rawBrain = signal.brain || signal.payload || signal;
        const brain = normalizeBrain(rawBrain);
        signal.handled = true;
        const sm = window.WsCompanion?.stateMachine;
        if (typeof sm?.reportBrain === "function") {
          const accepted = sm.reportBrain(rawBrain, { S, atMs: signal.atMs }) !== false;
          signal.accepted = accepted;
          if (!accepted) return;
          S.brain = typeof sm.brain === "function" ? sm.brain() : brain;
        } else {
          S.brain = brain;
          if (typeof S.runner?.fire === "function") {
            S.runner.fire(signal.kind, S.now, S.guards, signal);
          }
        }
        deps.markVrmActivity();
        deps.schedule();
        return;
      }
      if (typeof signal.kind === "string" && keyedGate.duplicate(signal, performance.now())) return;
      // The rail names the session behind the `!` even when the frame's
      // twin signal already startled her.
      if (signal.source === "rail" && signal.kind === "ask.open" && signal.reason && deps.isVrm() && S.vrmRailVisible &&
        !S.characterHidden && !S.doc.hidden && S.alertCtrl?.show(signal)) {
        S.alertUntil = S.now + ALERT_LINGER_MS;
        alertPill(undefined);
      }
      if (!S.pairs.observe(signal, performance.now())) fire(signal.kind, signal);
      deps.markVrmActivity();
      deps.schedule();
    }

    // headAnchor reads the rig's per-frame head crown projection (current
    // pose, O(1)); null falls back to the projected-bounds placement.
    function headAnchor() {
      return S.rig && typeof S.rig.getHeadAnchor === "function" ? S.rig.getHeadAnchor() : null;
    }

    // charBounds is the coarse projected AABB (TTL-cached mesh scan); with a
    // valid head anchor the pill skips it and the quip reads it lazily.
    function charBounds() {
      return S.rig?.getCharacterBounds?.();
    }

    // alertPill keeps the source pill up through its linger window and, for
    // an approval, for as long as that row still waits; then it hides.
    function alertPill(quipTop, anchor) {
      const src = S.alertCtrl?.isVisible() ? S.alertCtrl.current() : null;
      if (!src) return;
      const waiting = src.reason === "approval" && !!S.railEvents.pending?.(src.rid);
      if (!waiting && !(S.now < S.alertUntil)) { S.alertCtrl.hide(); return; }
      const ha = anchor === undefined ? headAnchor() : anchor;
      const haOk = !!(ha && Number.isFinite(ha.viewportX) && Number.isFinite(ha.viewportY));
      S.alertCtrl.position({
        vw: S.vw,
        vh: S.vh,
        headAnchor: ha,
        projectedBounds: haOk ? null : charBounds(),
        bodyBox: S.bodyBox,
        position: S.position,
        vrmHeight: S.vrmHeight,
        above: quipTop
      });
    }

    function reset(id, switched) {
      S.activeRid = id || "";
      S.state = window.WsShell.companionContext(S.activeRid ? "session" : "home");
      S.marks = Object.create(null);
      S.markedRid = undefined;
      S.railMark = null;
      railRectCache.clear();
      railReadJob?.cancel?.();
      railReadJob = null;
      railReadId = "";
      S.runner.reset();
      const smBrain = window.WsCompanion?.stateMachine?.brain?.();
      if (smBrain || S.brain) S.brain = normalizeBrain(smBrain || S.brain);
      S.pairs.clear();
      clearDialogue();
      // Arriving at the alert's session answers the pill.
      if (S.alertCtrl?.current()?.rid === S.activeRid) S.alertCtrl.hide();
      S.viewBeat = null;
      S.nextIdle = S.now + 45000;
      S.lastBusy = S.now;
      S.switchedAt = switched ? S.now : -Infinity;
      if (switched) {
        deps.abortVrmBreakout("session-switch");
        fire("route.switch");
      }
      updatePosture();
      deps.requestPack();
      deps.invalidated();
      deps.reportFocus();
    }

    function context(payload, frameRect) {
      const previous = S.state.activity;
      const previousComposer = S.marks["composer-top"];
      S.state = payload.activity === "streaming" ? { ...payload, activity: "replying" } : payload;
      S.frameBox = frameRect;
      S.marks = Object.create(null);
      for (const id of landmarks) {
        const m = payload.landmarks[id];
        if (!m || ![m.x, m.y, m.width, m.height].every(Number.isFinite) || m.width <= 0 || m.height <= 0) continue;
        const left = frameRect.left + m.x;
        const top = frameRect.top + m.y;
        S.marks[id] = { left, top, right: left + m.width, bottom: top + m.height, width: m.width, height: m.height, x: left + m.width / 2, y: top };
      }
      const composer = S.marks["composer-top"];
      if (composer?.left !== previousComposer?.left || composer?.y !== previousComposer?.y) {
        S.dirty = true;
      }
      deps.requestPack();
      updatePosture();
      for (const event of payload.events) {
        if (!event || typeof event.kind !== "string") continue;
        const token = typeof event.token === "string" ? event.token : "";
        const rid = token.startsWith("perm:") ? token.slice(5) : payload.sessionId;
        const cleanPayload = sanitizeInputSignalPayload(event.kind, event.payload);
        receiveSignal(cleanPayload
          ? { kind: event.kind, token, rid, source: "frame", payload: cleanPayload }
          : { kind: event.kind, token, rid, source: "frame" });
      }
      if (payload.events.length || previous !== S.state.activity) deps.markVrmActivity();
      deps.schedule();
    }

    function observeRail(fragment, id, baseline) {
      S.activeRid = id || "";
      S.markedRid = undefined;
      const signal = S.railEvents.read(fragment, S.activeRid, baseline);
      deps.reportFocus();
      updatePosture();
      if (signal) receiveSignal(signal);
      deps.schedule();
    }

    function measureRailLandmark(id) {
      if (!id || !S.rail) return null;
      const esc = typeof CSS !== "undefined" && typeof CSS.escape === "function"
        ? CSS.escape(id)
        : String(id).split("\\").join("\\\\").split('"').join('\\"');
      const row = S.rail.querySelector('.rs[data-rid="' + esc + '"]');
      let rect = row?.getBoundingClientRect();
      const parent = row?.closest(".rkids")?.previousElementSibling;
      if ((!rect?.width || !rect.height) && parent?.matches(railRowSelector)) rect = parent.getBoundingClientRect();
      if (rect?.width && rect.height && rect.right > 0 && rect.bottom > 0 && rect.left < S.vw && rect.top < S.vh) {
        return { x: rect.left + rect.width / 2, y: rect.top };
      }
      return null;
    }

    function refreshRailLandmark(id) {
      if (!id || !S.rail || S.cancel?.signal?.aborted || S.doc?.hidden) return;
      if (typeof window.wsReadPhase !== "function") {
        const mark = measureRailLandmark(id);
        railRectCache.set(id, mark);
        if (railRectCache.size > 32) railRectCache.delete(railRectCache.keys().next().value);
        S.markedRid = id;
        S.railMark = mark;
        return;
      }
      if (railReadJob && railReadId === id) return;
      railReadId = id;
      railReadJob = window.wsReadPhase(() => {
        railReadJob = null;
        if (railReadId !== id || S.cancel?.signal?.aborted || S.doc?.hidden || !S.rail) return;
        const mark = measureRailLandmark(id);
        railRectCache.set(id, mark);
        if (railRectCache.size > 32) railRectCache.delete(railRectCache.keys().next().value);
        S.markedRid = id;
        S.railMark = mark;
      }, { owner: "companion-stage", key: "rail-landmark" });
    }

    function railLandmark(id) {
      if (S.markedRid === id) return S.railMark;
      if (!id || !S.rail || S.cancel?.signal?.aborted) {
        S.markedRid = id;
        S.railMark = null;
        railReadJob?.cancel?.();
        railReadJob = null;
        railReadId = "";
        return null;
      }
      if (typeof window.wsReadPhase !== "function") {
        refreshRailLandmark(id);
        return S.railMark;
      }
      refreshRailLandmark(id);
      return railRectCache.has(id) ? railRectCache.get(id) : null;
    }

    function gazeMark(key, playing) {
      // Directional MixerState gaze is composed in 3D after clip evaluation.
      if (typeof key !== "string") return null;
      const signal = playing?.signal;
      const rid = signal?.rid || (!playing ? S.posture.rid : "");
      if (key === "rail-alert") return railLandmark(rid);
      if (key === "whiteboard-ask" && rid) {
        return (signal?.source === "frame" || rid === S.activeRid ? S.marks[key] : null) || railLandmark(rid);
      }
      return C.own(S.marks, key === "caret" ? "composer-top" : key);
    }

    function propAction(item) { return typeof item === "string" ? item : item?.id; }

    function setBeat(next, playing) {
      S.viewBeat = next;
      S.viewPlaying = playing;
      S.beat = next;
      S.viewStart = S.now;
      const renderPose = next.pose || "stand";
      S.view = S.rig.view(renderPose, next.gesture, next.expression || "idle", []);
      deps.markVrmActivity();
      S.node.dataset.pose = S.view.pose;
      S.node.dataset.scenario = playing?.entry.id || "";
      const rawFx = S.rig.prop?.(propAction(next.fx), "fx");
      S.fx = rawFx?.data ? rawFx : { ...(rawFx || { drawable: false, draw() {} }), data: C.own(C.fxDefaults, propAction(next.fx)) };
      S.lastCount = null;
    }

    function effects(playing, progress, age) {
      const def = S.fx?.data, count = playing?.count || 1;
      if (!playing) progress = def?.kind === "float" ? age % 2.3 / 2.3 : 0;
      if (!def && count < 2) {
        if (S.decoration) S.decoration.hidden = true;
        fxReadJob?.cancel?.();
        fxReadJob = null;
      } else {
        if (!S.decoration) {
          S.decoration = S.doc.createElement("div");
          S.decoration.className = "ws-companion-fx";
          S.decoration.setAttribute("aria-hidden", "true");
          S.node.insertBefore(S.decoration, S.menu);
        }
        if (S.lastCount !== count) {
          S.lastCount = count;
          S.decoration.replaceChildren();
          const glyphs = def?.kind === "particles" && Array.isArray(def.glyphs) ? def.glyphs : [def?.text || ""];
          for (const text of glyphs.slice(0, 8)) {
            const icon = S.doc.createElement("span");
            icon.textContent = typeof text === "string" ? text : "";
            S.decoration.append(icon);
          }
          if (count > 1) S.decoration.append("×" + count);
          S.decoration.style.color = typeof def?.color === "string" ? def.color : "";
          S.decoration.dataset.kind = def?.kind || "badge";
          S.decoration.hidden = false;
          if (typeof window.wsReadPhase === "function") {
            fxReadJob = window.wsReadPhase(() => {
              fxReadJob = null;
              if (S.cancel?.signal?.aborted || S.doc?.hidden || !S.decoration || S.decoration.hidden) return;
              S.fxWidth = S.decoration.offsetWidth || 36;
              S.fxHeight = S.decoration.offsetHeight || 24;
            }, { owner: "companion-stage", key: "fx-measure" });
          } else {
            S.fxWidth = S.decoration.offsetWidth || 36;
            S.fxHeight = S.decoration.offsetHeight || 24;
          }
        }
        S.decoration.hidden = false;
        const padX = def?.kind === "particles" ? 36 : 8;
        const padTop = def?.kind === "particles" ? 18 : 8;
        const fxW = S.fxWidth || 36;
        const fxH = S.fxHeight || 24;
        // Keep FX badges neatly perched near the upper-right of the bust,
        // anchored in document.body so .rail { overflow: hidden } never clips them.
        const minX = Math.max(padX, S.bodyBox.x + 12);
        const maxX = Math.max(minX, Math.min(S.vw - fxW - padX, S.bodyBox.x + S.bodyBox.width + 24));
        const fxX = clamp(S.position.x + S.size * 0.24, minX, maxX);
        const rawY = S.bodyBox.y + Math.round(S.vrmHeight * 0.14) - Math.round(Math.min(24, S.vrmHeight * 0.09) * progress);
        const minY = Math.max(padTop, S.bodyBox.y - 12);
        const maxY = Math.max(minY, Math.min(S.vh - fxH - 8, S.bodyBox.y + S.bodyBox.height - fxH - 8));
        const fxY = clamp(rawY, minY, maxY);
        S.decoration.style.transform = "translate3d(" + Math.round(fxX) + "px," + Math.round(fxY) + "px,0)";
        S.decoration.style.opacity = String(Math.min(1, (1 - progress) * 4, !playing && progress ? progress * 12 : 1));
        if (def?.kind === "particles") {
          const nodes = S.decoration.children;
          for (let i = 0; i < nodes.length; i++) {
            nodes[i].style.transform = "translate(" + (i - (nodes.length - 1) / 2) * progress * 52 +
              "px," + (-Math.sin(progress * Math.PI) * (10 + i * 3)) + "px)";
          }
        }
      }
      // Reveal during the same frame that anchors the bubble to the head.
      if (S.pendingQuip) {
        S.quipCtrl?.set(S.pendingQuip);
        S.pendingQuip = "";
      }
      let quipBox = null;
      // One crown projection per rendered frame, shared by quip and pill.
      const anchor = S.quipCtrl?.isVisible() || S.alertCtrl?.isVisible() ? headAnchor() : null;
      if (S.quipCtrl?.isVisible()) {
        quipBox = S.quipCtrl.position({
          vw: S.vw,
          vh: S.vh,
          isVrm: true,
          headAnchor: anchor,
          projectedBounds: charBounds,
          bodyBox: S.bodyBox,
          position: S.position,
          vrmHeight: S.vrmHeight,
          size: S.size
        });
      }
      alertPill(quipBox?.placement === "above" ? quipBox.top : undefined, anchor);
    }

    function look(age, dt, playing) {
      const gaze = S.beat.gaze;
      const key = gaze?.target === "dir" ? undefined : gaze;
      let x = S.home.rail && !S.cursorSeen ? 0.24 : (S.cursor.x - S.position.x) / 150;
      let y = S.home.rail && !S.cursorSeen ? -0.06 : (S.cursor.y - S.position.y + S.vrmHeight * 0.6) / 120;
      const mark = gazeMark(key, playing);
      if (mark) {
        x = (mark.x - S.position.x) / 160;
        y = (mark.y - S.position.y + S.vrmHeight * 0.61) / 160;
      } else if (key === "scan") { x = Math.sin(age * 3); y = 0.2; }
      else if (key === "up" || key === "down") { x = 0; y = key === "up" ? -1 : 1; }
      const easing = 1 - Math.exp(-dt / 75);
      S.gaze.x = mix(S.gaze.x, clamp(x, -1, 1), easing);
      S.gaze.y = mix(S.gaze.y, clamp(y, -1, 1), easing);
    }

    return {
      setActive(active) {
        railReadJob?.cancel?.(); railReadJob = null; railReadId = "";
        fxReadJob?.cancel?.(); fxReadJob = null;
        arriveWriteJob?.cancel?.(); arriveWriteJob = null;
        S.markedRid = undefined;
        if (!active) {
          for (const id of S.knockTimers) clearTimeout(id);
          S.knockTimers.clear(); arriveTimer = 0;
          S.knockFxLayer?.replaceChildren();
          S.unreadPop?.classList.remove("is-arriving");
          S.accountFrames?.();
        } else {
          // Geometry may have changed while observers were detached.
          railRectCache.clear(); S.lastCount = null;
        }
      },
      setMood,
      replayPhoneToRig,
      knockBody,
      phoneWake,
      syncUnread,
      brainUnread,
      markBrainRead,
      phoneState,
      command,
      reset,
      context,
      updatePosture,
      receiveSignal,
      observeRail,
      fire,
      setBeat,
      clearDialogue,
      effects,
      look
    };
  }

  C.stageInternals = {
    landmarks,
    RAIL_MIN_WIDTH,
    VRM_BREAKOUT_FPS,
    VRM_ACTIVE_FPS,
    VRM_IDLE_FPS,
    VRM_IDLE_AFTER_MS,
    VRM_SPLITTER_TRIM_PX,
    railRowSelector,
    tOr
  };
  C.stageSignals = { create };
  Object.assign(C, { phoneSnapNewer, railSignals, signalPairs, signalKeyedGate });
})(window.WsCompanion);
