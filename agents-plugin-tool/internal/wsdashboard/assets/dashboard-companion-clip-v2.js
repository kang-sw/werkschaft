(function () {
  "use strict";

  const C = window.WsCompanion || (window.WsCompanion = {});
  const v2Schema = "ws-companion-clip/v2";
  const motionKeys = Object.freeze(["wave", "point", "headrub", "coffee", "dangle", "phone_check", "laptop_work", "nod", "shake", "cheer"]);
  const BACKOFF_BASE_MS = 1000;
  const BACKOFF_CAP_MS = 30000;
  const WARN_COOLDOWN_MS = 5000;
  const WARN_MAX_ENTRIES = 64;
  // Publishers choose which stock gestures fire automatically.
  const safeKey = /^[a-z][a-z0-9_]{0,31}$/;
  const api = {};
  function nowMs() {
    return typeof performance !== "undefined" && typeof performance.now === "function"
      ? performance.now()
      : Date.now();
  }
  function isAbortError(err, signal) {
    return !!(signal?.aborted || err?.name === "AbortError");
  }
  function isTransientStatus(status) {
    return status === 408 || status === 425 || status === 429 || (status >= 500 && status < 600);
  }
  function extractErrorStatus(err) {
    let cur = err;
    for (let i = 0; i < 16 && cur && typeof cur === "object"; i++) {
      if (typeof cur.status === "number" && Number.isFinite(cur.status)) return cur.status;
      cur = cur.cause;
    }
    return undefined;
  }
  function extractErrorCategory(err, signal) {
    let cur = err;
    let sawNetwork = false;
    for (let i = 0; i < 16 && cur && typeof cur === "object"; i++) {
      if (cur.category === "aborted" || cur.category === "transient" || cur.category === "permanent") {
        return cur.category;
      }
      if (cur.isFetchNetwork) sawNetwork = true;
      cur = cur.cause;
    }
    if (isAbortError(err, signal)) return "aborted";
    const status = extractErrorStatus(err);
    if (status !== undefined) return isTransientStatus(status) ? "transient" : "permanent";
    if (sawNetwork) return "transient";
    return "permanent";
  }
  function leafCause(err) {
    let cur = err;
    for (let i = 0; i < 16 && cur && typeof cur === "object" && cur.cause && typeof cur.cause === "object"; i++) {
      cur = cur.cause;
    }
    return cur;
  }
  function attachErrorMeta(err, status, category) {
    if (!err || typeof err !== "object") return;
    try {
      if (status !== undefined && err.status === undefined) err.status = status;
      if (category && err.category === undefined) err.category = category;
    } catch (_) { /* ignore non-extensible errors */ }
  }
  function liveMotionKeys() {
    return motionKeys;
  }
  let modulePromise;

  function loadClipEngine() {
    if (!modulePromise) {
      modulePromise = import("/s/companion-clip-v2.mjs").catch(error => {
        modulePromise = undefined;
        throw error;
      });
    }
    return modulePromise;
  }

  function catalog(manifest) {
    const section = Object.hasOwn(manifest || {}, "clips_v2") && manifest.clips_v2;
    const actions = Object.create(null);
    const sentinels = Object.create(null);
    const normalize = (key, entry) => {
      if (!safeKey.test(key) || !entry || typeof entry !== "object") return null;
      return { ...entry, key, kind: "clip-v2", file: "clips-v2/" + key + ".clip2.json" };
    };
    for (const entry of Array.isArray(section?.actions) ? section.actions : []) {
      if (typeof entry?.key !== "string" || Object.hasOwn(actions, entry.key) || C.vrmSentinels?.RESERVED_SENTINEL_KEYS.includes(entry.key)) continue;
      const normalized = normalize(entry.key, entry);
      if (normalized) actions[entry.key] = normalized;
    }
    for (const [key, entry] of Object.entries(section?.sentinels || {})) {
      if (!C.vrmClip?.SENTINEL_KEYS.includes(key)) continue;
      const normalized = normalize(key, entry);
      if (normalized) sentinels[key] = normalized;
    }
    return { actions, sentinels, has: key => Object.hasOwn(actions, key) || Object.hasOwn(sentinels, key) };
  }

  async function open(pack, ref, signal, engine, sourceHint) {
    try {
      engine ||= await C.loadClipEngine();
    } catch (err) {
      const category = isAbortError(err, signal) ? "aborted"
        : (err instanceof TypeError || isTransientStatus(extractErrorStatus(err)) ? "transient" : "permanent");
      attachErrorMeta(err, extractErrorStatus(err), category);
      throw err;
    }
    const id = pack?.id;
    const rev = pack?.rev;
    const entries = catalog(pack?.manifest);
    const optional404Keys = new Set();
    let raw;
    try {
      const closure = await engine.loadClipClosure(ref, async (source, key) => {
        if (key === ref && source === "v2" && sourceHint === "v1" && !entries.has(key)) return undefined;
        let url;
        if (source === "std") {
          const parts = key.slice(4).split("/");
          url = "/api/companion/clips-v2/std/" + parts.map(encodeURIComponent).join("/") + ".clip2.json";
        } else {
          if (!id || !rev) return undefined;
          const v2 = source === "v2";
          url = "/api/companion/packs/" + encodeURIComponent(id) + (v2 ? "/clips-v2/" : "/clips/") +
            encodeURIComponent(key) + (v2 ? ".clip2.json" : ".clip.json") + "?rev=" + encodeURIComponent(rev);
        }
        let response;
        try {
          response = await fetch(url, { signal, credentials: "same-origin" });
        } catch (err) {
          if (err && typeof err === "object") {
            const abort = isAbortError(err, signal);
            if (!abort) err.isFetchNetwork = true;
            attachErrorMeta(err, undefined, abort ? "aborted" : "transient");
          }
          throw err;
        }
        if (response.status === 404 && !(source === "v2" && entries.has(key))) {
          optional404Keys.add(key);
          return undefined;
        }
        if (!response.ok) {
          const err = new Error("Clip request failed (" + response.status + ")");
          err.status = response.status;
          err.category = isTransientStatus(response.status) ? "transient" : "permanent";
          throw err;
        }
        let data;
        try {
          data = await response.text();
        } catch (err) {
          if (err && typeof err === "object") {
            const abort = isAbortError(err, signal);
            if (!abort) err.isFetchNetwork = true;
            attachErrorMeta(err, undefined, abort ? "aborted" : "transient");
          }
          throw err;
        }
        optional404Keys.delete(key);
        if (key === ref) raw = data;
        return data;
      });
      const program = engine.compileClosure(closure);
      const info = engine.createPlayback(program).info;
      return { raw, engine, program, document: closure.clips.get(ref).document, duration: info.duration / 1000, loop: info.loop };
    } catch (error) {
      let status = extractErrorStatus(error);
      let category = extractErrorCategory(error, signal);
      if (status === undefined && optional404Keys.size > 0) {
        const leaf = leafCause(error);
        if (leaf?.message === "missing local clip" || leaf?.message === "unknown std clip") {
          status = 404;
          category = "permanent";
        }
      }
      attachErrorMeta(error, status, category);
      throw error;
    }
  }

  function selection(pack, entries, action, sentinel) {
    function declared(key, source) {
      const v2 = entries[source][key];
      if (v2) return { ...v2, ref: key, source };
      if (entries.has(key)) return null;
      const legacy = C.vrmClip?.resolveEntry(pack, key, { isSentinel: source === "sentinels" });
      return legacy && { ...legacy, ref: key };
    }
    if (action) {
      const entry = declared(action, "actions");
      if (entry) return entry;
      if (!entries.has(action) && liveMotionKeys().includes(action)) return { key: action, ref: "std:motion/" + action, kind: "clip-v2", source: "builtins" };
    }
    if (sentinel) {
      const entry = declared(sentinel, "sentinels");
      if (entry || entries.has(sentinel)) return entry;
      if (C.vrmClip.SENTINEL_KEYS.includes(sentinel)) return { key: sentinel, ref: "std:motion/" + sentinel, kind: "clip-v2", source: "sentinels", overlay: true };
    }
    return null;
  }

  function resolveDirectedClip(pack, entries, beat, engine) {
    const dirKey = typeof engine?.liveBeatActionKey === "function" ? engine.liveBeatActionKey(beat)
      : (typeof beat.clip === "string" && beat.clip.length > 0 ? beat.clip
        : (typeof beat.gesture === "string" && beat.gesture.length > 0 ? beat.gesture : ""));
    if (!dirKey) return null;
    return dirKey.startsWith("std:")
      ? { key: dirKey.slice(11) || dirKey, ref: dirKey, kind: "clip-v2", source: "builtins" }
      : selection(pack, entries, dirKey, "");
  }

  function hasDirectedClip(pack, beat, engine) {
    return !!(beat && resolveDirectedClip(pack, catalog(pack?.manifest), beat, engine));
  }

  function createRuntime(pack, signal, runtimeOpts) {
    const legacy = C.vrmClip?.createPackClipRuntime(pack, signal);
    const entries = catalog(pack?.manifest);
    const durations = legacy?.getDurations() || Object.create(null);
    const downloads = new Map();
    const warnAt = new Map();
    let engine, mixer, warmPromise = null, pending = false, chosen = null, token, removed = false;
    let triggerSeq, classicSeq = 0, baseIsSentinel = false, directedActive = false;
    let pendingToken = null, pendingEntry = null, pendingOpts = null, pendingSentinel = false, pendingHadOverlays = false;
    let mixerState = null, suspended = false, suspendedEntry = "";
    let scriptStateDirty = false, lastScriptSyncResult = null, transientCount = 0;
    let directedOverlayBeat = null;
    let overlayResolution, mergedOverlay;
    let normalizedInput, normalizedResult;

    let markCallback = null, frameOnMark = null, frameToken = 0, spawnSink = null;
    const frameHooks = { scrub: false, legacy: undefined };

    function setCachedTransient(cached, flag) {
      const next = !!flag;
      if (!!cached.transient === next) return;
      cached.transient = next;
      transientCount += next ? 1 : -1;
    }

    function runtimeNow() {
      return typeof runtimeOpts?.now === "function" ? runtimeOpts.now() : nowMs();
    }

    function warnRateLimited(fingerprint, message, detail) {
      const now = runtimeNow();
      const prev = warnAt.get(fingerprint);
      if (prev !== undefined && now - prev.at < WARN_COOLDOWN_MS) {
        prev.suppressed++;
        return false;
      }
      const suppressed = prev ? prev.suppressed : 0;
      if (warnAt.size >= WARN_MAX_ENTRIES) {
        for (const [k, entry] of warnAt) {
          if (now - entry.at >= WARN_COOLDOWN_MS) warnAt.delete(k);
        }
        if (warnAt.size >= WARN_MAX_ENTRIES) warnAt.delete(warnAt.keys().next().value);
      }
      warnAt.set(fingerprint, { at: now, suppressed: 0 });
      const suffix = suppressed > 0 ? " (" + suppressed + " suppressed)" : "";
      if (typeof console !== "undefined") (console.warn || console.debug)?.call(console, "[companion-clip-v2]" + suffix, message, detail ?? "");
      return true;
    }

    function markClipId(clipKey) {
      if (typeof clipKey !== "string") return "";
      return clipKey.startsWith("std:motion/") ? clipKey.slice(11) : clipKey;
    }

    function dispatchMark(name, clipKey, timeSec) {
      const id = markClipId(clipKey);
      if (frameOnMark) frameOnMark(name, id, timeSec, frameToken);
      if (markCallback && markCallback !== frameOnMark) markCallback(name, id, timeSec, frameToken);
    }

    function cacheKeyOf(ref) {
      return ref.startsWith("std:") ? ref : (pack?.rev || "") + ":" + ref;
    }

    function resolveAsset(ref) {
      return ref ? downloads.get(cacheKeyOf(ref))?.asset : undefined;
    }

    function resolveScriptRef(clip) {
      if (typeof clip !== "string" || !clip) return null;
      if (clip.startsWith("std:") || entries.has(clip)) return clip;
      if (liveMotionKeys().includes(clip) || C.vrmClip?.SENTINEL_KEYS?.includes(clip)) return "std:motion/" + clip;
      return clip;
    }

    function preload(ref, kind, notify) {
      const cacheKey = cacheKeyOf(ref);
      let cached = downloads.get(cacheKey);
      if (cached) {
        if (notify) cached.notify = notify;
        if (cached.asset || cached.inFlight || cached.permanent) return cached;
        if (cached.transient && runtimeNow() < cached.nextRetryAt) return cached;
      } else {
        cached = { failures: 0 };
        downloads.set(cacheKey, cached);
      }
      if (notify) cached.notify = notify;
      const isStd = ref.startsWith("std:");
      const startedRev = isStd ? "" : (pack?.rev || "");
      const startedPackId = isStd ? "" : (pack?.id || "");
      const attemptId = (cached.attemptId || 0) + 1;
      const isRetry = attemptId > 1;
      cached.attemptId = attemptId;
      cached.inFlight = true;
      cached.failed = false;
      kind ||= C.vrmClip?.resolveEntry(pack, ref)?.kind;
      cached.promise = open(pack, ref, signal, engine, kind === "clip" ? "v1" : undefined).then(asset => {
        if (removed || signal?.aborted || downloads.get(cacheKey) !== cached || cached.attemptId !== attemptId ||
            (!isStd && (startedRev !== (pack?.rev || "") || startedPackId !== (pack?.id || "")))) {
          return undefined;
        }
        cached.inFlight = false;
        cached.failed = false;
        setCachedTransient(cached, false);
        cached.permanent = false;
        cached.failures = 0;
        cached.nextRetryAt = 0;
        cached.status = undefined;
        cached.category = undefined;
        cached.error = undefined;
        cached.asset = asset;
        if (isRetry) scriptStateDirty = true;
        cached.notify?.(asset);
        return asset;
      }).catch(err => {
        const stale = removed || signal?.aborted || downloads.get(cacheKey) !== cached || cached.attemptId !== attemptId ||
          (!isStd && (startedRev !== (pack?.rev || "") || startedPackId !== (pack?.id || "")));
        const category = extractErrorCategory(err, signal);
        if (stale || category === "aborted") {
          if (downloads.get(cacheKey) === cached && cached.attemptId === attemptId) {
            cached.inFlight = false;
            cached.promise = null;
          }
          return undefined;
        }
        const status = extractErrorStatus(err);
        cached.inFlight = false;
        cached.promise = null;
        cached.failed = category !== "transient";
        cached.status = status;
        cached.category = category;
        cached.error = err;
        if (category === "transient") {
          setCachedTransient(cached, true);
          cached.permanent = false;
          cached.failures = (cached.failures || 0) + 1;
          const delayMs = Math.min(BACKOFF_CAP_MS, BACKOFF_BASE_MS * Math.pow(2, cached.failures - 1));
          cached.nextRetryAt = runtimeNow() + delayMs;
        } else {
          setCachedTransient(cached, false);
          cached.permanent = true;
          cached.nextRetryAt = Infinity;
        }
        warnRateLimited(
          cacheKey + "|" + category + "|" + (status ?? ""),
          "Clip load failed (" + category + (status !== undefined ? " " + status : "") + "): " + ref,
          err
        );
        return undefined;
      });
      return cached;
    }

    function fillLegacyOpts(opts, asset, entry, isSentinel) {
      const { document } = asset;
      const loop = document.schema === v2Schema ? undefined : entry.loop ?? document.loop ?? !!C.vrmClip?.SENTINEL_LOOP_DEFAULT[entry.key];
      opts.loop = loop;
      opts.holdLast = isSentinel && entry.key === "phone_hold" && !loop;
    }

    function clearPendingLegacy() {
      pending = false;
      pendingToken = null;
      pendingEntry = null;
      pendingOpts = null;
      pendingSentinel = false;
      pendingHadOverlays = false;
    }

    function resolveProgram(ref) {
      const asset = resolveAsset(ref);
      if (asset) {
        if (pendingOpts && pendingEntry?.ref === ref) {
          fillLegacyOpts(pendingOpts, asset, pendingEntry, pendingSentinel);
          clearPendingLegacy();
        }
        return asset.program;
      }
      if (ref && engine && !removed) preload(ref);
      return undefined;
    }

    function normalizeLayer(layer) {
      if (!layer || typeof layer !== "object") return null;
      const ref = resolveScriptRef(layer.clip);
      if (!ref) return null;
      if (engine && !removed) preload(ref);
      return ref === layer.clip ? layer : { ...layer, clip: ref };
    }

    function normalizeOverlays(overlays) {
      if (!Array.isArray(overlays) || !overlays.length) return undefined;
      if (overlays === normalizedInput) return normalizedResult;
      const out = [];
      for (const layer of overlays) {
        if (layer?.id === engine.DIRECTED_OVERLAY_ID) continue;
        const next = normalizeLayer(layer);
        if (next) out.push(next);
      }
      normalizedInput = overlays;
      return normalizedResult = out.length ? out : undefined;
    }

    function resolveOverlay(key) {
      if (overlayResolution?.key === key && overlayResolution.pack === pack && overlayResolution.rev === pack?.rev) return overlayResolution.ref;
      const entry = resolveDirectedClip(pack, entries, { clip: key }, engine);
      if (entry && engine && !removed) preload(entry.ref, entry.kind);
      overlayResolution = { key, pack, rev: pack?.rev, ref: entry?.ref || null };
      return overlayResolution.ref;
    }

    function mergeOverlays(overlays) {
      const key = directedOverlayBeat?.overlay;
      if (!key) return overlays;
      const ref = resolveOverlay(key);
      if (!ref) return overlays;
      const seq = directedOverlayBeat.overlaySeq;
      if (mergedOverlay && mergedOverlay.scripts === overlays && mergedOverlay.key === key &&
          Object.is(mergedOverlay.seq, seq) && mergedOverlay.ref === ref) return mergedOverlay.result;
      // The mixer reads this array and retains layer values without mutating them.
      const directed = engine.adaptLegacyBeat(directedOverlayBeat, () => null, { resolveOverlay }).overlays;
      const result = overlays ? [...overlays, ...directed] : directed;
      mergedOverlay = { scripts: overlays, key, seq, ref, result };
      return result;
    }

    function demandRetryScriptLayers() {
      if (transientCount <= 0 || !mixerState || !engine || removed) return;
      if (mixerState.base && typeof mixerState.base === "object") {
        const ref = resolveScriptRef(mixerState.base.clip);
        if (ref) preload(ref);
      }
      if (Array.isArray(mixerState.overlays)) {
        for (const layer of mixerState.overlays) {
          if (!layer || typeof layer !== "object") continue;
          const ref = resolveScriptRef(layer.clip);
          if (ref) preload(ref);
        }
      }
    }

    function applyScriptOwnedState() {
      if (!mixer || !mixerState) return null;
      if (!scriptStateDirty) {
        if (transientCount > 0) demandRetryScriptLayers();
        return lastScriptSyncResult;
      }
      const overlays = mergeOverlays(normalizeOverlays(mixerState.overlays));
      const spawns = mixerState.spawns;
      const baseLayer = mixerState.base === null ? null : normalizeLayer(mixerState.base);
      chosen = null;
      clearPendingLegacy();
      baseIsSentinel = false;
      mixer.setState({ base: baseLayer, overlays, spawns });
      scriptStateDirty = false;
      return lastScriptSyncResult = baseLayer
        ? { clipEntry: { key: mixerState.base.clip, ref: baseLayer.clip, kind: "clip-v2", source: "script" }, isSentinel: false }
        : null;
    }

    function defaultDiagnostic(message) {
      if (typeof console !== "undefined") (console.debug || console.warn)?.call(console, "[companion-clip-v2]", message);
    }

    function warm() {
      if (removed || mixer) return Promise.resolve();
      if (warmPromise) return warmPromise;
      warmPromise = C.loadClipEngine().then(next => {
        if (removed || signal?.aborted || mixer) return;
        engine = next;
        mixer = engine.createLayeredClipMixer(resolveProgram, {
          onDiagnostic: runtimeOpts?.onDiagnostic || runtimeOpts?.onClipDiagnostic || defaultDiagnostic,
          onMark: dispatchMark,
          onSpawn: runtimeOpts?.onSpawn || runtimeOpts?.onClipSpawn || (entry => {
            if (spawnSink) spawnSink(entry);
            else (runtimeOpts?.onDiagnostic || runtimeOpts?.onClipDiagnostic || defaultDiagnostic)('spawn "' + entry.id + '" (seq ' + entry.seq + ') skipped: no spawn renderer installed');
          })
        });
        scriptStateDirty = true;
        if (suspended) mixer.suspend(true, suspendedEntry);
        if (mixerState) {
          if (!directedActive && mixerState.base !== undefined) applyScriptOwnedState();
          else {
            if (mixerState.base && typeof mixerState.base === "object") normalizeLayer(mixerState.base);
            normalizeOverlays(mixerState.overlays);
          }
        }
        // Selected animations and transitive refs preload before activation.
      }).catch(err => {
        warmPromise = null;
        if (!removed && !isAbortError(err, signal)) {
          warnRateLimited("warm|" + (err?.message || err), "Clip engine load failed", err);
        }
      });
      return warmPromise;
    }

    function setMixerState(nextState) {
      normalizedInput = normalizedResult = undefined;
      mixerState = nextState && typeof nextState === "object" ? nextState : null;
      scriptStateDirty = true;
      if (!mixerState) { lastScriptSyncResult = null; mixer?.resetSpawnDedupe(); }
      if (!mixer || !mixerState) return;
      if (!directedActive && mixerState.base !== undefined) applyScriptOwnedState();
      else {
        if (mixerState.base && typeof mixerState.base === "object") normalizeLayer(mixerState.base);
        normalizeOverlays(mixerState.overlays);
      }
    }

    function setMarkCallback(fn) {
      markCallback = typeof fn === "function" ? fn : null;
    }

    function suspend(flag, entry) {
      const next = !!flag, nextEntry = next ? (entry || "vrma") : "";
      if (suspended === next && suspendedEntry === nextEntry) return;
      if (suspended && !next) scriptStateDirty = true;
      suspended = next;
      suspendedEntry = nextEntry;
      mixer?.suspend(suspended, suspended ? suspendedEntry : undefined);
    }

    function applyLegacyBase(beat, entry, isSentinel, onDuration, nextTrigger, overlays, spawns, hasOverlays) {
      scriptStateDirty = true;
      if (chosen?.ref !== entry?.ref || nextTrigger !== triggerSeq) {
        token = {};
        classicSeq++;
        chosen = entry;
        triggerSeq = nextTrigger;
      }
      baseIsSentinel = isSentinel;
      const adapted = engine.adaptLegacyBeat(
        beat || (isSentinel ? null : entry ? { gesture: entry.key } : null),
        () => (isSentinel ? null : entry?.ref),
        { seq: classicSeq, passiveClip: isSentinel ? entry?.ref : null }
      );
      overlays = mergeOverlays(overlays);
      hasOverlays = !!(hasOverlays || overlays?.length);
      const desired = hasOverlays ? { ...adapted, overlays, spawns } : adapted;
      if (!entry) {
        clearPendingLegacy();
        mixer.setState(hasOverlays ? { base: null, overlays, spawns } : { base: null });
        return null;
      }
      if (entry.kind === "vrma") {
        clearPendingLegacy();
        if (!mixerState) mixer.stop(true);
        else suspend(true, entry.key);
        return { vrmaEntry: entry, isSentinel };
      }
      const before = pack?.rev;
      const cached = preload(entry.ref, entry.kind, asset => {
        if (isSentinel && before === pack?.rev) {
          durations[entry.key] = entry.duration_s ?? asset.duration;
          onDuration?.(durations);
        }
      });
      if (cached.asset) {
        clearPendingLegacy();
        const opts = { token, duration_s: entry.duration_s };
        fillLegacyOpts(opts, cached.asset, entry, isSentinel);
        mixer.setState(desired, opts);
      } else if (cached.failed) {
        clearPendingLegacy();
        if (hasOverlays) mixer.setState({ base: null, overlays, spawns }, { immediate: true });
        else mixer.stop(true);
      } else if (cached.transient && !cached.inFlight) {
        const opts = pendingToken === token ? pendingOpts : { token, duration_s: entry.duration_s };
        clearPendingLegacy();
        mixer.setState(desired, opts);
      } else {
        pending = true;
        if (pendingToken !== token || hasOverlays || pendingHadOverlays) {
          if (pendingToken !== token) {
            pendingToken = token;
            pendingEntry = entry;
            pendingSentinel = isSentinel;
            pendingOpts = { token, duration_s: entry.duration_s };
          }
          pendingHadOverlays = hasOverlays;
          mixer.setState(desired, pendingOpts);
        }
      }
      return { clipEntry: entry, isSentinel };
    }

    function sync(action, sentinel, onDuration, nextTrigger, hasLegacyAnimation, opts) {
      const directedBeat = opts?.directedBeat || null;
      const dirEntry = directedBeat ? resolveDirectedClip(pack, entries, directedBeat, engine) : null;
      if (directedOverlayBeat?.overlay !== directedBeat?.overlay || directedOverlayBeat?.overlaySeq !== directedBeat?.overlaySeq) scriptStateDirty = true;
      directedOverlayBeat = directedBeat;
      const prevDirected = directedActive;
      directedActive = !!dirEntry;
      if (prevDirected !== directedActive) scriptStateDirty = true;
      if (!mixer) {
        const selected = dirEntry || selection(pack, entries, action, sentinel);
        const entry = !dirEntry && selected?.overlay && hasLegacyAnimation ? null : selected;
        const isSentinel = !dirEntry && entry?.source === "sentinels";
        const legacyAction = entries.has(action) ? "" : action;
        const legacySentinel = entries.has(sentinel) ? "" : sentinel;
        return entry?.kind === "clip-v2" && entry.source !== "builtins" && entries.has(entry.key)
          ? { clipEntry: entry, isSentinel }
          : legacy?.sync(legacyAction, legacySentinel, onDuration, nextTrigger);
      }
      if (!mixerState) {
        const selected = dirEntry || selection(pack, entries, action, sentinel);
        const entry = !dirEntry && selected?.overlay && hasLegacyAnimation ? null : selected;
        const isSentinel = !dirEntry && entry?.source === "sentinels";
        return applyLegacyBase(directedBeat || (action ? { gesture: action } : null), entry, isSentinel, onDuration, nextTrigger, undefined, undefined, false);
      }
      if (!dirEntry && mixerState.base !== undefined) return applyScriptOwnedState();
      const overlays = normalizeOverlays(mixerState.overlays);
      const spawns = mixerState.spawns;
      const hasOverlays = !!(overlays?.length || spawns?.length);
      if (dirEntry) {
        return applyLegacyBase(directedBeat, dirEntry, false, onDuration, nextTrigger, overlays, spawns, hasOverlays);
      }
      if (mixerState.base === undefined) {
        const selected = selection(pack, entries, action, sentinel);
        const entry = selected?.overlay && hasLegacyAnimation ? null : selected;
        const isSentinel = entry?.source === "sentinels";
        return applyLegacyBase(directedBeat || (action ? { gesture: action } : null), entry, isSentinel, onDuration, nextTrigger, overlays, spawns, hasOverlays);
      }
      return applyScriptOwnedState();
    }

    function frame(dt, inputs, hooks) {
      if (!mixer) return [];
      frameToken++;
      frameOnMark = hooks?.onMark || null;
      frameHooks.scrub = !!hooks?.scrub;
      frameHooks.legacy = hooks?.legacy;
      try {
        return mixer.frame(dt, inputs, frameHooks);
      } finally {
        frameOnMark = null;
      }
    }

    return {
      warm, sync, frame, setMixerState, setMarkCallback, suspend,
      hasDirectedClip: beat => !!(beat && resolveDirectedClip(pack, entries, beat, engine)),
      setSpawnSink(fn) { spawnSink = typeof fn === "function" ? fn : null; },
      continuity: () => mixer?.continuity() || null,
      step: dt => mixer ? null : legacy?.step(dt),
      stop(immediate) { scriptStateDirty = true; clearPendingLegacy(); mixer?.stop(immediate); legacy?.stop(immediate); },
      mixerEngine: () => mixer ? engine : null,
      isOneShotActive: () => mixer ? (mixer.oneShot() || pending) : !!legacy?.isOneShotActive(),
      getDurations: () => durations,
      getState() {
        if (!mixer) return legacy?.getState() || null;
        const state = mixer.state();
        if (!state || (!mixerState && state.layers?.every(l => l.finished))) return null;
        const primaryClip = state.layers?.[0]?.clip;
        return { ...state, isSentinel: baseIsSentinel, schema: resolveAsset(primaryClip)?.document.schema };
      },
      dispose() {
        removed = true;
        warmPromise = null;
        clearPendingLegacy();
        markCallback = spawnSink = null;
        mixer?.stop(true);
        legacy?.dispose();
        transientCount = 0;
        downloads.clear();
        warnAt.clear();
      }
    };
  }

  C.loadClipEngine = loadClipEngine;
  Object.assign(api, { catalog, open, createRuntime, selection, resolveDirectedClip, hasDirectedClip, motionKeys, liveMotionKeys, schema: v2Schema });
  C.clipV2 = api;
})();
