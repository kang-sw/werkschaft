(function (C) {
  "use strict";

  // Messenger and Brain events go to the update conductor. Explicit
  // Puppeteer phone commands retain a bounded hold and snapshot suppression.
  const PUPPETEER_HOLD_MIN_MS = 1000;
  const PUPPETEER_HOLD_DEFAULT_MS = 8000;
  const PUPPETEER_HOLD_MAX_MS = 15000;

  const PHONE_HOLD_GESTURES = new Set(["phone_pickup", "phone_typing"]);
  const PHONE_RELEASE_GESTURES = new Set(["phone_putdown", "phone_merong_facedown", "phone_buzz"]);
  const BRAIN_RELEASE_KINDS = new Set(["brain_work_start", "subagent_event", "brain_idle"]);
  const BRAIN_PHASES = new Set(["working", "waiting_subagent", "bg_job", "idle"]);
  const BRAIN_COUNT_MAX = 9999;

  const BRAIN_SIGNAL_KINDS = {
    brain_subagent_spawn: "subagent.spawn",
    brain_subagent_done: "subagent.done",
    brain_mail_send: "mail.send",
    brain_mail_recv: "mail.recv"
  };
  let signalHandler = null;

  function clampBrainCount(val) {
    const n = Number(val);
    if (!Number.isFinite(n) || n <= 0) return 0;
    return Math.min(BRAIN_COUNT_MAX, Math.floor(n));
  }

  function normalizeBrainPhase(raw) {
    if (typeof raw !== "string") return "idle";
    const phase = raw.trim().toLowerCase();
    return BRAIN_PHASES.has(phase) ? phase : "idle";
  }

  function hasBrainPhasePayload(payload, kind) {
    if (kind === "brain_phase" || kind === "brain_snapshot") return true;
    if (kind === "handoff" && !(typeof payload.replyId === "string" && payload.replyId.trim())) return true;
    return typeof payload.phase === "string" && BRAIN_PHASES.has(payload.phase.trim().toLowerCase());
  }

  function extractBrainSeq(payload) {
    if (!payload || typeof payload !== "object") return undefined;
    const raw = payload.activity_seq !== undefined && payload.activity_seq !== null ? payload.activity_seq : payload.seq;
    if (raw === undefined || raw === null || raw === "" || typeof raw === "boolean") return undefined;
    const n = Number(raw);
    return Number.isFinite(n) && n >= 0 ? Math.floor(n) : undefined;
  }

  function normalizeBrainState(payload, kind) {
    const hasRid = Object.prototype.hasOwnProperty.call(payload, "replyId");
    const rid = typeof payload.replyId === "string" ? payload.replyId.trim() : "";
    const epoch = normalizeEpoch(payload.epoch);
    const seq = extractBrainSeq(payload);
    const out = (kind === "handoff" && !rid && typeof payload.phase !== "string")
      ? { phase: "idle", runningSubagents: 0, runningExecJobs: 0 }
      : {
        phase: normalizeBrainPhase(payload.phase),
        runningSubagents: clampBrainCount(payload.runningSubagents),
        runningExecJobs: clampBrainCount(payload.runningExecJobs)
      };
    if (hasRid || kind === "handoff") out.replyId = rid;
    if (epoch) out.epoch = epoch;
    if (seq !== undefined) out.seq = seq;
    if (kind) out.kind = kind;
    return out;
  }

  function forwardBrainState(brain) {
    if (typeof signalHandler === "function") {
      const sig = { kind: "brain.state", source: "brain", brain };
      signalHandler(sig);
      if (sig.handled) return sig.accepted !== false;
    }
    if (typeof C.stateMachine?.reportBrain === "function") {
      return C.stateMachine.reportBrain(brain) !== false;
    }
    return true;
  }
  let puppeteerHoldActive = false;
  let puppeteerTimer = 0;
  let lastCommandSeq = 0;
  let lastCommandEpoch = "";
  let lastBrainSeq = 0;
  let lastBrainHasSeq = false;
  let lastBrainEpoch = "";
  let lastBrainIdentity = "";
  let customTrigger = null;

  function normalizeEpoch(raw) {
    if (typeof raw === "number") {
      return Number.isFinite(raw) && raw !== 0 ? String(raw) : "";
    }
    if (typeof raw === "string") {
      return raw.trim();
    }
    return "";
  }

  function clampMs(raw, min, max, fallback) {
    const n = Number(raw);
    if (!Number.isFinite(n) || n <= 0) return fallback;
    return Math.max(min, Math.min(max, Math.round(n)));
  }

  function clearTimer(id) {
    if (id && typeof clearTimeout === "function") clearTimeout(id);
    return 0;
  }

  function invokeGesture(name) {
    if (typeof customTrigger === "function") return !!customTrigger(name);
    if (typeof C.triggerGesture === "function") {
      const ok = !!C.triggerGesture(name);
      if (ok) {
        if (PHONE_HOLD_GESTURES.has(name)) C.phoneWake?.();
        C.wakeStage?.();
      }
      return ok;
    }
    return false;
  }

  function clearPuppeteerHold() {
    puppeteerHoldActive = false;
    puppeteerTimer = clearTimer(puppeteerTimer);
  }

  function armPuppeteerHold(ttlMs) {
    clearPuppeteerHold();
    puppeteerHoldActive = true;
    const ms = clampMs(ttlMs, PUPPETEER_HOLD_MIN_MS, PUPPETEER_HOLD_MAX_MS, PUPPETEER_HOLD_DEFAULT_MS);
    if (typeof setTimeout === "function") {
      puppeteerTimer = setTimeout(() => {
        puppeteerTimer = 0;
        if (!puppeteerHoldActive) return;
        puppeteerHoldActive = false;
        invokeGesture("phone_putdown");
      }, ms);
    }
  }

  function isPhoneHoldActive() {
    return puppeteerHoldActive;
  }

  function onUserSend() {
    C.stateMachine.reportSignal("user:message_send", { surface: "companion-messenger" });
    return true;
  }

  // Admit each command once per daemon epoch, independently of visual priority.
  function admitCommand(payload) {
    if (!payload || typeof payload !== "object") return true;
    const epoch = normalizeEpoch(payload.epoch);
    if (epoch && epoch !== lastCommandEpoch) {
      lastCommandEpoch = epoch;
      lastCommandSeq = 0;
    }
    const seq = Number(payload.seq);
    if (Number.isFinite(seq) && seq > 0) {
      if (seq <= lastCommandSeq) return false;
      lastCommandSeq = seq;
    }
    return true;
  }

  function applyCommand(payload) {
    const g = typeof payload.gesture === "string" ? payload.gesture.trim().toLowerCase() : "";
    if (!g.startsWith("phone_")) return;

    if (PHONE_HOLD_GESTURES.has(g)) {
      armPuppeteerHold(payload.ttl_ms);
    } else if (PHONE_RELEASE_GESTURES.has(g)) {
      clearPuppeteerHold();
    }
  }

  function onCommand(payload) {
    if (!admitCommand(payload)) return false;
    if (payload) applyCommand(payload);
    return true;
  }

  // onBrainState processes additive shell rail SSE "companion-brain-state"
  // notifications ({ epoch, kind, replyId, seq }) through the conductor,
  // including work/subagent/idle transitions while Messenger is closed.
  function onBrainState(payload) {
    if (!payload || typeof payload !== "object") return false;
    const kind = typeof payload.kind === "string" ? payload.kind.trim().toLowerCase() : "";
    const hasRid = Object.prototype.hasOwnProperty.call(payload, "replyId");
    const rid = typeof payload.replyId === "string" ? payload.replyId.trim() : "";
    const isClear = (kind === "handoff" && !rid) || (hasRid && !rid && !!lastBrainIdentity);
    const epoch = normalizeEpoch(payload.epoch);
    if (epoch && epoch !== lastBrainEpoch) {
      lastBrainEpoch = epoch;
      lastBrainSeq = 0;
      lastBrainHasSeq = false;
    }
    const seq = extractBrainSeq(payload);
    if (seq !== undefined) {
      if (lastBrainHasSeq && seq <= lastBrainSeq) return false;
      lastBrainSeq = seq;
      lastBrainHasSeq = true;
    }
    if (isClear) {
      lastBrainIdentity = "";
    } else if (rid && rid !== lastBrainIdentity) {
      lastBrainIdentity = rid;
    }
    const hasBrain = hasBrainPhasePayload(payload, kind);
    if (!kind && !hasBrain) return false;
    let handled = false;
    if (hasBrain) {
      if (forwardBrainState(normalizeBrainState(payload, kind))) handled = true;
    }
    const stageKind = BRAIN_SIGNAL_KINDS[kind];
    if (stageKind) {
      // Drone/mail choreography for Brain's own subagents and mail. The token
      // is the viewed-session relay's kind:rid:key, so the stage fires once
      // even when Brain is also the session shown in the main pane.
      const key = typeof payload.key === "string" ? payload.key.trim() : "";
      if (!key || !rid || typeof signalHandler !== "function") return handled;
      signalHandler({ kind: stageKind, token: stageKind + ":" + rid + ":" + key, rid, source: "brain" });
      return true;
    }
    if (BRAIN_RELEASE_KINDS.has(kind)) {
      C.stateMachine.reportSignal("brain:state", { state: kind === "brain_work_start" ? "work_start" : kind === "subagent_event" ? "subagent" : "idle" });
      return true;
    }
    return handled;
  }

  // A Puppeteer hold masks stale non-phone_active snapshots, such as buzz
  // or laptop_ambient updates that would flicker the phone down.
  function suppressPhoneSnapshot(snap) {
    if (!isPhoneHoldActive()) return false;
    if (!snap || typeof snap !== "object") return false;
    if (snap.state === "phone_active" || snap.posture === "phone" || snap.phoneFaceDown) {
      return false;
    }
    return true;
  }

  function resetSeq() {
    lastCommandSeq = 0;
    lastCommandEpoch = "";
    lastBrainSeq = 0;
    lastBrainHasSeq = false;
    lastBrainEpoch = "";
    lastBrainIdentity = "";
  }

  function reset() {
    clearPuppeteerHold();
    resetSeq();
    C.stateMachine?.resetBrain?.();
  }

  function setTriggerHandler(fn) {
    customTrigger = typeof fn === "function" ? fn : null;
  }

  function setSignalHandler(fn) {
    signalHandler = typeof fn === "function" ? fn : null;
  }

  function debugState() {
    return {
      puppeteerHoldActive,
      phoneHoldActive: isPhoneHoldActive(),
      lastCommandSeq,
      lastCommandEpoch,
      lastBrainSeq,
      lastBrainEpoch
    };
  }

  C.reflex = {
    PUPPETEER_HOLD_MAX_MS,
    onUserSend,
    onCommand,
    admitCommand,
    applyCommand,
    onBrainState,
    isPhoneHoldActive,
    suppressPhoneSnapshot,
    resetSeq,
    reset,
    setTriggerHandler,
    setSignalHandler,
    debugState
  };
})(window.WsCompanion);
