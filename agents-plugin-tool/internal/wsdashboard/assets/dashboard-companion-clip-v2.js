(function () {
  "use strict";

  const C = window.WsCompanion || (window.WsCompanion = {});
  const v2Schema = "ws-companion-clip/v2";
  const motionKeys = Object.freeze(["wave", "point", "headrub", "coffee", "dangle", "phone_check", "laptop_work", "nod", "shake", "cheer"]);
  // Stock motions that raise/move an arm. Held out of live default playback
  // (selection + vocabulary) until polished in Rig Studio; assets stay intact,
  // Studio opens them by explicit ref, and pack-authored clips are unaffected.
  const armMotionKeys = Object.freeze(["wave", "point", "headrub", "coffee", "phone_check", "cheer"]);
  const safeKey = /^[a-z][a-z0-9_]{0,31}$/;
  const api = { allowStockArmClips: false };
  function liveMotionKeys() {
    return api.allowStockArmClips ? motionKeys : motionKeys.filter(key => !armMotionKeys.includes(key));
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
      if (typeof entry?.key !== "string" || Object.hasOwn(actions, entry.key)) continue;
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
    engine ||= await C.loadClipEngine();
    const id = pack?.id;
    const rev = pack?.rev;
    const entries = catalog(pack?.manifest);
    let raw;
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
      const response = await fetch(url, { signal, credentials: "same-origin" });
      if (response.status === 404 && !(source === "v2" && entries.has(key))) return undefined;
      if (!response.ok) throw new Error("Clip request failed (" + response.status + ")");
      const data = await response.text();
      if (key === ref) raw = data;
      return data;
    });
    const program = engine.compileClosure(closure);
    const info = engine.createPlayback(program).info;
    return { raw, engine, program, document: closure.clips.get(ref).document, duration: info.duration / 1000, loop: info.loop };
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
      if (sentinel === "laptop_work") return { key: sentinel, ref: "std:motion/laptop_work", kind: "clip-v2", source: "sentinels", overlay: true };
    }
    return null;
  }

  function createRuntime(pack, signal) {
    const legacy = C.vrmClip?.createPackClipRuntime(pack, signal);
    const entries = catalog(pack?.manifest);
    const durations = legacy?.getDurations() || Object.create(null);
    const downloads = new Map();
    let engine, player, pending, chosen, token, removed, activeProgram;
    let triggerSeq;
    function preload(ref, kind, notify) {
      const cacheKey = ref.startsWith("std:") ? ref : (pack?.rev || "") + ":" + ref;
      if (downloads.has(cacheKey)) return downloads.get(cacheKey);
      const cached = {};
      downloads.set(cacheKey, cached);
      cached.promise = open(pack, ref, signal, engine, kind === "clip" ? "v1" : undefined).then(asset => {
        if (!removed) { cached.asset = asset; notify?.(asset); }
        return asset;
      }).catch(() => { cached.failed = true; });
      return cached;
    }

    function warm() {
      return C.loadClipEngine().then(next => {
        if (removed) return;
        engine = next;
        player = engine.createPlayer();
        // The selected animation and its transitive refs preload before play.
      }).catch(() => {});
    }

    function sync(action, sentinel, onDuration, nextTrigger, hasLegacyAnimation) {
      const selected = selection(pack, entries, action, sentinel);
      const entry = selected?.overlay && hasLegacyAnimation ? null : selected;
      const isSentinel = entry?.source === "sentinels";
      if (!player) {
        const legacyAction = entries.has(action) ? "" : action;
        const legacySentinel = entries.has(sentinel) ? "" : sentinel;
        return entry?.kind === "clip-v2" && entry.source !== "builtins" && entries.has(entry.key)
          ? { clipEntry: entry, isSentinel }
          : legacy?.sync(legacyAction, legacySentinel, onDuration, nextTrigger);
      }
      if (chosen?.ref !== entry?.ref || nextTrigger !== triggerSeq) {
        token = {};
        chosen = entry;
        triggerSeq = nextTrigger;
      }
      pending = false;
      if (!entry || entry.kind === "vrma") {
        player.stop(entry?.kind === "vrma");
        activeProgram = undefined;
        return entry ? { vrmaEntry: entry, isSentinel } : null;
      }
      const before = pack?.rev;
      const cached = preload(entry.ref, entry.kind, asset => {
        if (isSentinel && before === pack?.rev) {
          durations[entry.key] = entry.duration_s ?? asset.duration;
          onDuration?.(durations);
        }
      });
      if (cached.asset) {
        const { program, document } = cached.asset;
        const loop = document.schema === v2Schema ? undefined : entry.loop ?? document.loop ?? !!C.vrmClip?.SENTINEL_LOOP_DEFAULT[entry.key];
        player.play(program, {
          token, loop, duration_s: entry.duration_s,
          holdLast: isSentinel && entry.key === "phone_hold" && !loop
        });
        activeProgram = cached.asset;
      } else {
        pending = !cached.failed;
        if (cached.failed) { player.stop(false); activeProgram = undefined; }
      }
      return { clipEntry: entry, isSentinel };
    }

    return {
      warm, sync,
      frame: (dt, inputs, hooks) => player?.frame(dt, inputs, hooks) || [],
      step: dt => player ? null : legacy?.step(dt),
      stop(immediate) { player?.stop(immediate); legacy?.stop(immediate); },
      mixerEngine: () => player ? engine : null,
      isOneShotActive: () => player ? (player.oneShot() || pending) : !!legacy?.isOneShotActive(),
      getDurations: () => durations,
      getState() {
        if (!player) return legacy?.getState() || null;
        const state = player.state();
        return state && { ...state, isSentinel: chosen?.source === "sentinels", schema: activeProgram?.document.schema };
      },
      dispose() { removed = true; player?.stop(true); legacy?.dispose(); downloads.clear(); }
    };
  }

  C.loadClipEngine = loadClipEngine;
  Object.assign(api, { catalog, open, createRuntime, selection, motionKeys, armMotionKeys, liveMotionKeys, schema: v2Schema });
  C.clipV2 = api;
})();
