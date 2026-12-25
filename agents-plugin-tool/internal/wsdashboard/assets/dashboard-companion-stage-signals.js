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
        asks: row.dataset.asks === undefined ? null : row.dataset.asks,
        unheldAsks: row.dataset.unheldAsks === undefined ? null : row.dataset.unheldAsks, title: row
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
        // Held asks are user-deferred: prefer data-unheld-asks (empty means
        // none) and fall back to raw asks only when an older server omits it.
        const rawAsks = row.unheldAsks != null ? row.unheldAsks : row.asks;
        const asks = rawAsks == null ? null : new Set(rawAsks.trim().split(/\s+/).filter(Boolean));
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

