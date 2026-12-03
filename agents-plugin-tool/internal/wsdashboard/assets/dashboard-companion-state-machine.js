(function () {
  "use strict";

  // Stage integration of a pack's sandboxed state-machine script.
  //
  // The classic scenario runner stays the arbitration authority. attach()
  // wraps the stage runner's fire(): urgent kinds (scenarios above the script
  // band) and passthrough kinds play classically at once; a mapped kind goes
  // to the script, whose validated intent enters the runner through inject()
  // (capped at 55, so urgent beats and directed Puppeteer beats at 62 always
  // win). A null intent, a fallback, a timeout or an intent dropped by the
  // urgent-posture guard replays the ORIGINAL fire() call, so a silent or
  // broken script behaves exactly like the built-in engine. Puppeteer
  // direct() and the co-lead path are never touched.
  //
  // A per-pack "Use built-in engine" preference (localStorage, synced over
  // BroadcastChannel) detaches the script without a reload. Rig Studio posts
  // { type: "script", packId, etag } on the same channel when a pack's script
  // changes; the stage then loads that revision at once (no polling), also
  // for a pack that had no script when it was attached.

  const C = window.WsCompanion || (window.WsCompanion = {});
  // Settings (dashboard-settings-companion-packs.js) and Rig Studio
  // (STATE_MACHINE_CHANNEL) load without this bundle and mirror these two;
  // stage-integration.test.ts pins all three copies together.
  const CHANNEL = "ws-companion-state-machine";
  const PREF = "ws.companion.stateMachine.builtin.";
  const BEAT = ["pose", "expression", "gesture", "gaze", "fx", "stage", "prop", "clip"];
  let modulePromise = null;
  let host = null;
  let current = null;
  // The attached pack that had no script, so a Studio "script" message can
  // start one without a pack reload.
  let dormant = null;
  let channel = null;
  let last = { packId: "", status: "none", reason: "" };
  const boundStages = new WeakSet();
  const warned = new Set();

  function loadLib() {
    if (!modulePromise) {
      modulePromise = import("/s/companion-state-machine.mjs").catch(error => {
        modulePromise = null;
        throw error;
      });
    }
    return modulePromise;
  }

  function warnOnce(message) {
    if (warned.has(message) || warned.size > 64) return;
    warned.add(message);
    console.debug("[companion state machine] " + message);
  }

  function prefersBuiltin(packId) {
    try { return !!packId && window.localStorage?.getItem(PREF + packId) === "1"; } catch (_) { return false; }
  }

  function post(message) {
    try { ensureChannel()?.postMessage(message); } catch (_) { /* a closed channel only loses the sync */ }
  }

  function setBuiltin(packId, builtin) {
    if (!packId) return;
    try {
      if (builtin) window.localStorage?.setItem(PREF + packId, "1");
      else window.localStorage?.removeItem(PREF + packId);
    } catch (_) { /* storage may be unavailable; the broadcast still applies */ }
    post({ type: "engine", packId, builtin: !!builtin });
    engineChanged(packId, !!builtin);
  }

  // eligible: the daemon serves a script whenever it holds bytes for it. A
  // broken disk copy (sm.error with bytes) keeps the last good script served,
  // so only a missing or never-loaded script leaves the stage classic.
  function eligible(pack) {
    const sm = pack?.stateMachine;
    return !!(pack?.id && sm && typeof sm === "object" && !sm.missing && sm.bytes > 0);
  }

  // The intent catalog through the shared builder (lib.scriptCatalog, which
  // Rig Studio's simulator uses too): clip-v2 keys and the stage's expression
  // / gesture vocabulary united with the merged scenario table's names.
  function catalogOf(lib, pack, table) {
    const vocab = C.vrmVocabulary?.(pack) || {};
    const catalog = lib.scriptCatalog({
      clipCatalog: C.clipV2?.catalog?.(pack?.manifest),
      expressions: [...Object.keys(vocab.expressions || {}), ...Object.keys(pack?.expressionMap || {})],
      gestures: Object.keys(vocab.gestures || {})
    }, table);
    return { catalog, clipKeys: new Set(catalog.clips) };
  }

  // liveCounts reads the stage's authoritative counters: the messenger unread
  // count (syncUnread) and the rail's open asks / approvals. A count the stage
  // has not read yet is left to the translator's own tally.
  function liveCounts(S) {
    const out = {};
    if (Number.isFinite(S.unreadCount)) out.unreadCount = S.unreadCount;
    const rail = S.railEvents?.counts?.();
    if (rail) {
      out.openAsks = rail.openAsks;
      out.pendingApprovals = rail.pendingApprovals;
    }
    return out;
  }

  // wrapRunner installs the script path on one runner object. It is pure over
  // its inputs (S fields, the runner, and opts.lib / opts.host) so it can be
  // exercised without a browser. Returns { ctx, apply, unwrap, translator }.
  function wrapRunner(S, runner, opts) {
    const { lib, host: sandbox } = opts;
    const orig = { fire: runner.fire, reset: runner.reset, clear: runner.clear, endReply: runner.endReply };
    const translator = lib.createClassicTranslator(() => liveCounts(S));
    const urgent = new Set([...lib.URGENT_CLASSIC_KINDS, ...lib.urgentClassicKinds(opts.table || {})]);
    const catalog = opts.catalog || { clips: [], expressions: [], gestures: [] };
    let epoch = 0;
    let replyEpoch = 0;
    let live = true;

    function ctx() {
      const counts = translator.counters();
      const activity = S.posture?.activity;
      return {
        lead: {
          sessionId: S.activeRid || "",
          phase: activity === "streaming" ? "replying" : activity,
          openAsks: counts.openAsks,
          runningSubagents: counts.runningSubagents,
          inactive: S.sessionInactive === true
        },
        rail: { pendingApprovals: counts.pendingApprovals, failures: counts.failures, completions: counts.completions },
        ui: { windowMode: "docked", clockMs: Date.now() },
        messenger: { unreadCount: counts.unreadCount },
        catalog
      };
    }

    function blocked() {
      return lib.shouldDropScriptIntent({ activity: S.posture?.activity, now: S.now, alertUntil: S.alertUntil });
    }

    // Intent -> runner beats, mirroring scenarioRunner's `{ ...data, ...step }`.
    // A clip plays through the gesture path when the pack's clip-v2 catalog
    // has it (the rig resolves clip-v2 action keys as gestures); otherwise
    // the stage has no public clip hook, so it is dropped with a diagnostic.
    function beatsOf(intent) {
      const top = {};
      for (const field of BEAT) if (intent[field] !== undefined) top[field] = intent[field];
      const steps = Array.isArray(intent.steps) && intent.steps.length ? intent.steps
        : Object.keys(top).length ? [{ ms: intent.durationMs ?? 1000 }] : [];
      return steps.map(step => {
        const beat = { ...top, ...step };
        if (beat.clip !== undefined) {
          if (!beat.gesture && opts.clipKeys?.has(beat.clip)) beat.gesture = beat.clip;
          else warnOnce("clip \"" + beat.clip + "\" has no stage hook" + (beat.gesture ? " beside a gesture" : "") + "; ignored");
          delete beat.clip;
        }
        return beat;
      });
    }

    function apply(intent, now, kind, signal) {
      const beats = beatsOf(intent);
      const accepted = beats.length > 0 &&
        runner.inject(beats, now, intent.priority, intent.id || "script", kind || undefined, signal);
      const ms = beats.reduce((total, beat) => total + (beat.ms || 0), 0) || intent.durationMs || 0;
      // Speech-only intents obey the same holder rule as inject: never over a
      // directed (62) or higher-priority beat.
      const free = () => (runner.tick(now)?.entry.priority ?? -Infinity) <= Math.min(55, intent.priority);
      const spoken = !!intent.speech && (accepted || !beats.length && free()) && !!opts.speak?.(intent.speech, ms);
      if (accepted || spoken) opts.wake?.();
      return accepted;
    }

    function fire(kind, now, guards, signal) {
      if (!live) return orig.fire.call(runner, kind, now, guards, signal);
      const token = typeof signal?.token === "string" ? signal.token : undefined;
      const event = translator.translate(kind, now, { idleMs: guards?.idleMs, inactive: S.sessionInactive === true, token });
      const active = sandbox.state().status === "active";
      if (!event || !active || urgent.has(kind)) {
        orig.fire.call(runner, kind, now, guards, signal);
        // Urgent kinds still reach the script for its own state; the intent is discarded.
        if (event && active) sandbox.onEvent(event, ctx()).catch(() => {});
        return;
      }
      const at = epoch, reply = replyEpoch, snapshot = guards ? { ...guards } : guards;
      const settle = result => {
        // reset()/clear() or a finished reply since dispatch would have
        // removed the classic beat too; a replaced runner is gone.
        if (at !== epoch || S.runner !== runner || kind === "session.replying" && reply !== replyEpoch) return;
        const intent = result && !result.fallback ? result.intent : null;
        if (live && intent && !blocked()) {
          apply(intent, now, kind, signal);
          return;
        }
        orig.fire.call(runner, kind, now, snapshot, signal);
      };
      sandbox.onEvent(event, ctx()).then(settle, () => settle(null));
    }

    runner.fire = fire;
    runner.reset = function () { epoch++; return orig.reset.apply(runner, arguments); };
    runner.clear = function () { epoch++; return orig.clear.apply(runner, arguments); };
    runner.endReply = function () { replyEpoch++; return orig.endReply.apply(runner, arguments); };

    return {
      ctx, apply, translator,
      onTick(intent) {
        if (live && S.runner === runner && !blocked()) apply(intent, S.now, null, null);
      },
      unwrap() {
        if (!live) return;
        live = false;
        Object.assign(runner, orig);
      }
    };
  }

  function speak(S, text, ms) {
    if (!text || !S.rig || !S.vrmRailVisible || S.doc?.hidden || S.rig.isContextLost?.()) return false;
    const ttl = Math.min(15000, Math.max(2500, ms || 0));
    const durationMs = Math.min(ttl, C.vrmSpeech?.estimateDurationMs?.(text) || ttl);
    S.quipUntil = performance.now() + durationMs;
    S.pendingQuip = text;
    S.rig.startSpeech?.(text, { durationMs, mouthOnly: true });
    return true;
  }

  function wake(S) {
    S.lastVrmActivityAt = performance.now();
    C.wakeStage?.();
  }

  function report(S, packId, status, reason) {
    last = { packId: packId || "", status, reason: reason || "" };
    if (S?.node?.dataset) {
      if (status === "none") delete S.node.dataset.stateMachine;
      else S.node.dataset.stateMachine = status;
    }
    try { window.dispatchEvent(new CustomEvent("ws-companion-state-machine", { detail: { ...last } })); } catch (_) { /* no window events */ }
    post({ type: "status", ...last });
  }

  function reportState(att, state) {
    if (current !== att) return;
    if (state?.status === "active") report(att.S, att.pack.id, "active", "");
    else if (state?.status === "fallback") report(att.S, att.pack.id, "fallback", state.reason);
  }

  function onDiagnostic(diagnostic) {
    const att = current;
    if (!att || diagnostic.packId !== att.pack.id || diagnostic.etag !== revOf(att)) return;
    if (diagnostic.kind === "fallback") report(att.S, att.pack.id, "fallback", diagnostic.message);
    else if (diagnostic.kind === "ready") report(att.S, att.pack.id, "active", "");
    else if (diagnostic.message) warnOnce(diagnostic.kind + ": " + diagnostic.message);
  }

  function stop(att) {
    att.stopTicker?.();
    att.stopTicker = null;
    att.wrap?.unwrap();
    att.wrap = null;
  }

  function disposeHost() {
    host?.dispose();
    host = null;
  }

  // The script revision an attachment runs: the pack's, or a newer one Studio announced.
  function revOf(att) {
    return att.etag || att.pack.rev;
  }

  // fetchScript reads the pack's script at rev. The rev is pack-wide, so a
  // clip or pack.json save between the announcement and this read answers 409
  // with the current rev; the script itself may be unchanged, so the read
  // follows that rev a few times instead of falling back. Resolves
  // { text, rev } with the rev actually served.
  async function fetchScript(packId, rev, signal) {
    let want = rev;
    for (let attempt = 0; attempt < 3; attempt++) {
      const url = "/api/companion/packs/" + encodeURIComponent(packId) + "/state-machine?rev=" + encodeURIComponent(want);
      const response = await fetch(url, { credentials: "same-origin", signal });
      const next = response.status === 409 ? response.headers?.get?.("X-Companion-Current-Rev") : "";
      if (next && next !== want) {
        want = next;
        continue;
      }
      if (!response.ok) throw new Error("the script could not be fetched (HTTP " + response.status + ")");
      return { text: await response.text(), rev: want };
    }
    throw new Error("the script could not be fetched (the pack kept changing)");
  }

  async function start(att) {
    report(att.S, att.pack.id, "loading", "");
    let lib, scriptText;
    let rev = revOf(att);
    const wanted = rev;
    try {
      lib = await loadLib();
      const got = await fetchScript(att.pack.id, rev, att.S.cancel?.signal);
      scriptText = got.text;
      rev = got.rev;
    } catch (error) {
      if (current === att && revOf(att) === wanted) report(att.S, att.pack.id, "fallback", String(error?.message || error));
      return;
    }
    if (current !== att || att.wrap || revOf(att) !== wanted || prefersBuiltin(att.pack.id)) return;
    // Diagnostics and later announcements compare against the served rev.
    att.etag = rev;
    const table = lib.mergeScenarioTable(window.WsCompanionBuiltins?.scenarios || {}, att.pack.manifest?.scenarios);
    const { catalog, clipKeys } = catalogOf(lib, att.pack, table);
    if (!host) {
      host = lib.createSandboxHost();
      host.onDiagnostic(onDiagnostic);
    }
    att.wrap = wrapRunner(att.S, att.runner, {
      lib, host, table, catalog, clipKeys,
      speak: (text, ms) => speak(att.S, text, ms),
      wake: () => wake(att.S)
    });
    // The stage clears a pack without a new attach (no pack / a 2D pack); the
    // ticker notices the stage dropped this pack and releases the sandbox.
    att.stopTicker = host.startTicker(() => {
      if (att.S.model !== att.pack && current === att) queueMicrotask(() => {
        if (current !== att) return;
        detach();
        disposeHost();
        report(att.S, "", "none", "");
      });
      return att.wrap?.ctx() || {};
    }, intent => att.wrap?.onTick(intent));
    try {
      reportState(att, await host.load({ packId: att.pack.id, etag: rev, scriptText, builtinScenarios: table, ctx: att.wrap.ctx() }));
    } catch (error) {
      if (current === att) report(att.S, att.pack.id, "fallback", String(error?.message || error));
    }
  }

  function detach() {
    if (current) stop(current);
    current = null;
    dormant = null;
  }

  // Studio announced a new script revision for packId: reload it in place.
  // A pack attached without a script starts one (the stage's pack object is
  // unchanged, so its runner and ticker bookkeeping stay valid).
  function scriptChanged(packId, etag) {
    if (current && current.pack.id === packId) {
      const att = current;
      if (revOf(att) === etag) return;
      att.etag = etag;
      if (prefersBuiltin(packId)) return;
      stop(att);
      start(att);
    } else if (dormant && dormant.pack.id === packId && dormant.S.model === dormant.pack && !dormant.S.cancel?.signal?.aborted) {
      activate(dormant.S, dormant.pack, etag);
    }
  }

  function bindStage(S) {
    const signal = S.cancel?.signal;
    if (!signal || boundStages.has(S)) return;
    boundStages.add(S);
    signal.addEventListener("abort", () => {
      if (current?.S !== S) return;
      detach();
      disposeHost();
    }, { once: true });
  }

  // attach is called by the stage each time a pack activates, right after it
  // builds the pack's runner. Without an eligible script it only detaches.
  function attach(S, pack) {
    detach();
    ensureChannel();
    bindStage(S);
    if (!eligible(pack)) {
      disposeHost();
      dormant = pack?.id ? { S, pack } : null;
      report(S, pack?.id, "none", "");
      return;
    }
    activate(S, pack, "");
  }

  function activate(S, pack, etag) {
    dormant = null;
    const att = current = { S, pack, runner: S.runner, wrap: null, stopTicker: null, etag };
    if (prefersBuiltin(pack.id)) {
      disposeHost();
      report(S, pack.id, "builtin", "");
      return;
    }
    start(att);
  }

  function engineChanged(packId, builtin) {
    const att = current;
    if (!att || att.pack.id !== packId) return;
    if (builtin) {
      stop(att);
      disposeHost();
      report(att.S, packId, "builtin", "");
    } else if (!att.wrap) {
      start(att);
    }
  }

  function retry(packId) {
    const att = current;
    if (!att || att.pack.id !== packId || prefersBuiltin(packId)) return;
    if (att.wrap && host) {
      report(att.S, packId, "loading", "");
      host.retry().then(state => reportState(att, state), () => {});
    } else {
      stop(att);
      start(att);
    }
  }

  function ensureChannel() {
    if (channel || typeof BroadcastChannel !== "function") return channel;
    try {
      channel = new BroadcastChannel(CHANNEL);
      channel.addEventListener("message", ev => {
        const data = ev?.data;
        if (!data || typeof data !== "object") return;
        if (data.type === "engine" && typeof data.packId === "string") engineChanged(data.packId, data.builtin === true);
        else if (data.type === "retry" && typeof data.packId === "string") retry(data.packId);
        else if (data.type === "script" && typeof data.packId === "string" && typeof data.etag === "string" && data.etag) scriptChanged(data.packId, data.etag);
        else if (data.type === "status-request" && current) post({ type: "status", ...last });
      });
    } catch (_) { channel = null; }
    return channel;
  }

  C.stateMachine = {
    attach, detach, wrapRunner, retry, setBuiltin, prefersBuiltin, eligible, fetchScript,
    status() { return { ...last }; },
    CHANNEL, PREF
  };
})();
