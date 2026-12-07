(function (C) {
  "use strict";
  // The built-in scenarios and effect badges (a pack's fx registry may omit
  // them) come from dashboard-companion-builtins.js, which the daemon's agent
  // director reads too.
  const { scenarios: starters, fx: fxDefaults } = window.WsCompanionBuiltins;

  // Routine direction outranks ambient rules. Urgent alerts and drag win.
  const directedPriority = 62;
  const directedTTL = { min: 1000, max: 15000 };
  const quipLimit = 140;

  const passive = {
    idle: { pose: "stand", expression: "idle", gaze: "cursor" },
    doze: { pose: "perched", expression: "idle_doze", gaze: "cursor", fx: "zzz" },
    user_typing: { pose: "perched", expression: "idle", gaze: "caret" },
    replying: { pose: "typing", expression: "focused", gaze: "scan" },
    tool: { pose: "stand", expression: "focused", gaze: "scan" },
    // Thinking keeps the eyes open and blinking; the VRM co-lead rolls them up
    // and side to side (gaze "up" + fx "ponder"), so no half-lidded face.
    thinking: { pose: "stand", expression: "idle", gaze: "up", fx: "ponder" },
    // A sustained wait is calm and attentive; the `oo` startle and `!` belong
    // to the ask.open beat (attention_point), and the source pill persists.
    permission: { pose: "stand", expression: "focused", gaze: "whiteboard-ask" },
    error: { pose: "stand", expression: "cry", gaze: "down" }
  };

  function passiveBeats(overrides) {
    const beats = Object.create(null);
    for (const [state, fallback] of Object.entries(passive)) {
      const alias = state === "replying" ? "streaming" : state === "user_typing" ? "typing_user" : "";
      const exact = C.own(overrides, state);
      const patch = C.record(exact) ? exact : C.own(overrides, alias);
      const beat = beats[state] = { ...fallback };
      for (const field of ["pose", "gesture", "expression", "gaze", "stage", "fx", "prop"]) {
        const value = C.record(patch) && C.own(patch, field);
        if (C.timingId(value) || field === "gaze" && typeof value === "string" &&
            value.startsWith("prop:") && C.timingId(value.slice(5))) beat[field] = value;
      }
    }
    beats.typing_user = beats.user_typing;
    beats.streaming = beats.replying;
    return beats;
  }

  const bodyFields = ["pose", "gesture", "expression", "gaze", "stage", "prop", "fx", "steps", "durationMs", "spawn"];
  function hasBody(data) { return bodyFields.some(field => Object.hasOwn(data, field)); }

  function scenarioRunner(overrides) {
    const registry = new Map();
    const streakLimit = new Map();
    for (const id of new Set([...Object.keys(starters), ...Object.keys(overrides || {})])) {
      const data = { ...C.own(starters, id), ...C.own(overrides, id) };
      if (data.disabled) continue;
      // A flat override explicitly carrying a duration replaces starter choreography.
      const patch = C.own(overrides, id);
      if (patch && Object.hasOwn(patch, "durationMs") && !Object.hasOwn(patch, "steps")) delete data.steps;
      const beats = data.steps?.map(step => ({ ...data, ...step })) || [{ ...data, ms: data.durationMs ?? 1000 }];
      const entry = { id, priority: data.priority ?? 0, cooldown: data.cooldownMs ?? 0, when: data.when, beats, body: hasBody(data), pop: data.pop };
      const events = Array.isArray(data.on) ? data.on : [data.on];
      for (const event of events) {
        if (!event) continue;
        if (!registry.has(event)) registry.set(event, []);
        registry.get(event).push(entry);
        if (data.when?.streak) streakLimit.set(event, Math.max(streakLimit.get(event) || 0, data.when.streak));
      }
    }
    for (const list of registry.values()) list.sort((a, b) => b.priority - a.priority);

    const hooks = {};
    const history = new Map();
    const starts = new Map();
    const cueStarts = new Map();
    const cueHistory = new Map();
    let playing = null;
    let directed = null;
    let isDragging = false;

    function matches(guard, samples, now, state) {
      if (!guard) return true;
      if (guard.routeKind && state.routeKind !== guard.routeKind) return false;
      if (guard.pose && state.pose !== guard.pose) return false;
      if (state.idleMs < (guard.idleMs ?? 0)) return false;
      if (guard.streak && (samples?.length < guard.streak || !samples ||
          now - samples[samples.length - guard.streak] > (guard.windowMs ?? 4000))) return false;
      if (guard.hourRange) {
        const hour = new Date().getHours(), [start, end] = guard.hourRange;
        if (!(start <= end ? hour >= start && hour < end : hour >= start || hour < end)) return false;
      }
      return true;
    }

    function cue(event, now, state, onCue) {
      const list = registry.get(event);
      if (!list) return;
      let samples = cueHistory.get(event);
      const limit = streakLimit.get(event);
      if (limit) {
        if (!samples) cueHistory.set(event, samples = []);
        samples.push(now);
        if (samples.length > limit) samples.shift();
      }
      for (const entry of list) {
        if (!entry.pop || now - (cueStarts.get(entry.id) ?? -Infinity) < entry.cooldown ||
            !matches(entry.when, samples, now, state)) continue;
        cueStarts.set(entry.id, now);
        onCue(entry.pop);
      }
    }

    function fire(event, now, state, signal) {
      if (!registry.get(event)?.some(entry => entry.body)) return;
      let samples = history.get(event);
      const limit = streakLimit.get(event);
      if (limit) {
        if (!samples) history.set(event, samples = []);
        samples.push(now);
        if (samples.length > limit) samples.shift();
      }
      tick(now, state.dragging);
      const simultaneous = playing?.signal && now - playing.start < 300;
      const entry = registry.get(event).find(choice =>
        choice.body && Math.max(playing?.entry.priority ?? -Infinity, directed?.entry.priority ?? -Infinity) <= choice.priority &&
        !(simultaneous && signal?.source === "rail" && playing.signal.source === "frame" && playing.entry.priority === choice.priority) &&
        (now - (starts.get(choice.id) ?? -Infinity) >= choice.cooldown ||
          simultaneous && signal?.source === "frame" && playing.signal.source === "rail" && playing.entry === choice) &&
        matches(choice.when, samples, now, state));
      if (!entry) return;
      directed = null;
      starts.set(entry.id, now);
      playing = { entry, index: 0, start: now, beat: entry.beats[0], count: 1, signal };
      hooks.onStep?.(playing.beat, playing);
    }

    // A state-machine script's beats enter the same arbitration as fire():
    // they play only when nothing of higher priority (a playing rule beat or
    // a directed Puppeteer beat) holds the stage, and never above the script
    // band (55), so urgent kinds and directed beats are never displaced. The
    // event and signal keep fire()'s streak samples and frame/rail twin rule.
    function inject(beats, now, priority, id = "script", event, signal) {
      beats = (Array.isArray(beats) ? beats : []).filter(beat => C.record(beat) && Number.isFinite(beat.ms));
      if (!beats.length || !Number.isFinite(priority)) return false;
      priority = Math.min(55, priority);
      const limit = event && streakLimit.get(event);
      if (limit) {
        let samples = history.get(event);
        if (!samples) history.set(event, samples = []);
        samples.push(now);
        if (samples.length > limit) samples.shift();
      }
      tick(now);
      if (Math.max(playing?.entry.priority ?? -Infinity, directed?.entry.priority ?? -Infinity) > priority) return false;
      if (playing?.signal && now - playing.start < 300 && signal?.source === "rail" &&
          playing.signal.source === "frame" && playing.entry.priority === priority) return false;
      directed = null;
      starts.set(id, now);
      playing = { entry: { id, priority, cooldown: 0, beats }, index: 0, start: now, beat: beats[0], count: 1, signal: signal || null };
      hooks.onStep?.(playing.beat, playing);
      return true;
    }

    function advance(current, now, dragging) {
      if (!current || now >= (current.until ?? Infinity)) return null;
      while (now - current.start >= current.beat.ms) {
        if (current.beat.stage === "pendulum-drag" && dragging) break;
        const next = current.entry.beats[current.index + 1];
        if (!next) return current.until === undefined ? null : current;
        current.start += current.beat.ms;
        current.beat = next;
        current.index++;
        hooks.onStep?.(current.beat, current);
      }
      return current;
    }

    function tick(now, dragging = isDragging) {
      isDragging = dragging;
      playing = advance(playing, now, dragging);
      directed = advance(directed, now, dragging);
      return directed || playing;
    }

    function acceptsDirect() {
      return (playing?.entry.priority ?? -Infinity) <= directedPriority;
    }

    function direct(beat, now, ttlMs, id = "directed", partial = false) {
      if (!acceptsDirect()) return false;
      const beats = (Array.isArray(beat) ? beat : [beat]).filter(C.record);
      if (!beats.length) return false;
      const ttl = C.clamp(Number.isFinite(ttlMs) ? ttlMs : 0, directedTTL.min, directedTTL.max);
      const entry = { id, priority: directedPriority, cooldown: 0, beats };
      directed = { entry, index: 0, start: now, beat: beats[0], count: 1, until: now + ttl, partial };
      hooks.onStep?.(directed.beat, directed);
      return true;
    }

    return {
      fire, cue, inject, tick, direct, acceptsDirect, hooks,
      ruleBeat() { return playing; },
      directedBeat(now) {
        if (!directed) return null;
        if (Number.isFinite(now) && now >= directed.until) return null;
        return directed.beat || null;
      },
      scenario(id) {
        for (const list of registry.values()) {
          const entry = list.find(choice => choice.id === id);
          if (entry) return entry;
        }
        return null;
      },
      preferFrame(signal) {
        if (playing?.signal?.token === signal.token) playing.signal = { ...playing.signal, ...signal };
      },
      endReply() { if (playing?.entry.id === "working_tatata") playing = null; },
      clear() { playing = directed = null; },
      reset() { playing = directed = null; isDragging = false; history.clear(); starts.clear(); cueHistory.clear(); cueStarts.clear(); }
    };
  }

  const stageEffects = {
    stay: { keyframes: [{ p: 0 }] },
    "hop-bounce": { keyframes: [
      { p: 0, ease: "easeIn" }, { p: 0.28, lift: 0.035, sx: 1.09, sy: 0.88, ease: "easeOut" },
      { p: 0.53, lift: -0.25, sx: 0.96, sy: 1.07, ease: "easeIn" },
      { p: 0.82, lift: 0.018, sx: 1.08, sy: 0.93, ease: "overshoot" }, { p: 1 }
    ] },
    "double-hop": { keyframes: [
      { p: 0 }, { p: 0.15, lift: 0.03, sy: 0.86, ease: "easeOut" },
      { p: 0.33, lift: -0.3, sy: 1.04, ease: "easeIn" },
      { p: 0.52, lift: 0.024, sy: 0.91, ease: "easeOut" },
      { p: 0.69, lift: -0.18, sy: 1.03, ease: "easeIn" },
      { p: 0.88, lift: 0.012, sy: 0.95, ease: "overshoot" }, { p: 1 }
    ] },
    "squash-pop": { keyframes: [
      { p: 0 }, { p: 0.18, sy: 0.8, sx: 1.14, ease: "overshoot" },
      { p: 0.42, sy: 1.12, sx: 0.93, ease: "easeOut" },
      { p: 0.72, sy: 0.97, sx: 1.025 }, { p: 1 }
    ] },
    "anticipate-launch": { keyframes: [
      { p: 0, ease: "easeIn" }, { p: 0.24, lift: 0.035, sy: 0.9, ease: "easeOut" },
      { p: 0.36, lift: -0.1, sy: 1.07, ease: "easeOut" }, { p: 0.55, lift: 0.012, sy: 0.98 },
      { p: 0.72 }, { p: 1 }
    ] },
    "settle-sigh": { keyframes: [
      { p: 0, ease: "easeOut" }, { p: 0.36, lift: -0.04, sy: 1.08, ease: "easeInOut" },
      { p: 0.76, lift: 0.018, sx: 1.025, sy: 0.94, ease: "easeOut" }, { p: 1 }
    ] }
  };

  const propMotions = {
    attach: { keyframes: [{ p: 0 }] },
    orbit: { keyframes: [
      { p: 0, offsetX: 0.5, ease: "easeInOut" }, { p: 0.25, offsetY: 0.24, ease: "easeInOut" },
      { p: 0.5, offsetX: -0.5, ease: "easeInOut" }, { p: 0.75, offsetY: -0.24, ease: "easeInOut" },
      { p: 1, offsetX: 0.5 }
    ] },
    "hand-liftoff": { keyframes: [
      { p: 0, along: 0 }, { p: 0.21, along: 0, rotDeg: -8, ease: "easeOut" },
      { p: 0.42, along: 0.32, arcY: -0.42, rotDeg: 8, ease: "easeInOut" },
      { p: 0.73, along: 0.8, arcY: -0.62, rotDeg: -5, ease: "overshoot" },
      { p: 0.94, along: 1.012, arcY: -0.035 }, { p: 1 }
    ] },
    "arc-to-landmark": { keyframes: [
      { p: 0, along: 0, ease: "easeOut" }, { p: 0.52, along: 0.52, arcY: -0.75, ease: "easeIn" }, { p: 1 }
    ] },
    "bonk-from-edge": { edge: "away", recoil: { start: 0.425, peak: 0.49, end: 0.73, lift: -0.045, angle: 0.22 }, keyframes: [
      { p: 0, along: 0, rotDeg: -18, ease: "easeIn" },
      { p: 0.425, rotDeg: 5, ease: "easeOut" },
      { p: 0.63, offsetX: -0.35, arcY: -0.24, rotDeg: -26, ease: "easeIn" },
      { p: 0.93, offsetX: -0.7, arcY: 0.45, rotDeg: -52, alpha: 0 }, { p: 1, alpha: 0 }
    ] },
    burst: { keyframes: [
      { p: 0, scale: 0.65, ease: "easeOut" }, { p: 0.3, offsetX: 0.08, arcY: -0.5, scale: 1.1 },
      { p: 1, offsetX: 0.2, arcY: -1, alpha: 0 }
    ] }
  };

  function timing(manifest = {}) {
    const drag = C.record(manifest.physics) && C.record(manifest.physics.drag) ? manifest.physics.drag : {};
    return {
      passive: passiveBeats(manifest.passive),
      stage: C.compileCurves(stageEffects, manifest.stageEffects, manifest.easings),
      prop: C.compileCurves(propMotions, manifest.propMotions, manifest.easings, true),
      drag: {
        stiffness: C.bounded(drag.stiffness, 5, 300, 42),
        damping: C.bounded(drag.damping, 0.5, 40, 7.5),
        impulse: C.bounded(drag.impulse, 0, 0.5, 0.07),
        maxSwing: C.bounded(drag.maxDeg, 0, 45, 18) * C.RAD,
        bodyFallbackScale: C.bounded(drag.bodyFallbackScale, 0, 1, 0.65)
      }
    };
  }

  // commandId returns id when a registry holds it, applying that registry's
  // fallback chain, or when it is a built-in; otherwise "" (the field drops).
  function commandId(id, registries, builtins) {
    if (!C.timingId(id)) return "";
    for (const registry of registries) {
      if (!C.record(registry) || !Object.hasOwn(registry, id)) continue;
      const found = C.resolveEntry(registry, id, null);
      if (found) return found.id;
    }
    return builtins && Object.hasOwn(builtins, id) ? id : "";
  }

  function commandQuip(text) {
    if (typeof text !== "string") return "";
    return Array.from(text.replace(/[\u0000-\u001f\u007f-\u009f]+/g, " ").trim()).slice(0, quipLimit).join("").trim();
  }

  // directedCommand validates a companion-command payload against the active
  // VRM pack vocabulary, the built-in fx badges, and the runner's scenarios.
  // An unknown ID drops only its field; a command left with nothing to show is
  // null. The quip is plain text of at most 140 code points.
  function directedCommand(command, pack, sharedOrRunner, maybeRunner) {
    if (!C.record(command)) return null;
    const runner = maybeRunner || sharedOrRunner;
    const vrmVocab = pack?.renderer === "vrm" ? (C.vrmVocabulary?.(pack) || {}) : {};
    const patch = {};
    const fields = [
      ["expression", [vrmVocab.expressions]],
      ["gesture", [vrmVocab.gestures]],
      ["prop", [vrmVocab.props]],
      ["fx", [], fxDefaults]
    ];
    for (const [field, registries, builtins] of fields) {
      const id = commandId(command[field], registries, builtins);
      if (id) patch[field] = id;
    }
    if (C.timingId(command.pose)) patch.pose = command.pose;
    if (C.timingId(command.gaze) || typeof command.gaze === "string" &&
        command.gaze.startsWith("prop:") && C.timingId(command.gaze.slice(5))) patch.gaze = command.gaze;
    const quip = commandQuip(command.quip);
    const rawBreakout = typeof command.breakout === "string" ? command.breakout.trim().toLowerCase() : "";
    const breakout = rawBreakout === "bleed" || rawBreakout === "roam" ? rawBreakout : "";
    const rawTarget = typeof command.breakout_target === "string" ? command.breakout_target
      : (typeof command.breakoutTarget === "string" ? command.breakoutTarget : "");
    const breakoutTarget = rawTarget.replace(/[\u0000-\u001f\u007f-\u009f]+/g, " ").trim().slice(0, 64);
    if (breakout) {
      patch.breakout = breakout;
      if (breakoutTarget) patch.breakoutTarget = breakoutTarget;
    }
    const scenario = C.timingId(command.scenario) && runner?.scenario ? runner.scenario(command.scenario) : null;
    const visual = scenario || Object.keys(patch).length;
    if (!visual && !quip) return null;
    const ttl = C.clamp(Number.isFinite(command.ttl_ms) ? command.ttl_ms : 0, directedTTL.min, directedTTL.max);
    const beats = scenario && (scenario.body || Object.keys(patch).length) ? scenario.beats.map(step => ({ ...step, ...patch })) : Object.keys(patch).length ? [patch] : [];
    return { id: scenario?.id || "directed", ttl, quip, breakout, breakoutTarget, beats, pop: scenario?.pop, partial: !scenario };
  }

  function disabledNotificationCues(table) {
    return Object.entries(starters)
      .filter(([id, cue]) => cue.pop && ["agent_spawn", "agent_done", "mail_sent", "mail_new"].includes(cue.pop.id) && table?.[id]?.disabled === true)
      .map(([, cue]) => cue.pop.id);
  }

  Object.assign(C, { disabledNotificationCues, scenarioRunner, timing, directedCommand, fxDefaults });
})(window.WsCompanion);
