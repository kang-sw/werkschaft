(function () {
  "use strict";
  const base = "/api/companion/packs";

  function own(obj, key) { return obj && Object.hasOwn(obj, key) ? obj[key] : undefined; }
  function vrmModel(file) { return typeof file === "string" && /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\.vrm$/.test(file) && !file.includes(".."); }
  function vrmaFile(file) { return typeof file === "string" && /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\.vrma$/.test(file) && !file.includes(".."); }
  function clipRelFile(file) { return typeof file === "string" && /^clips\/[a-z][a-z0-9_]{0,31}\.(clip\.json|vrma)$/.test(file); }
  function clipKeyId(key) { return typeof key === "string" && /^[a-z][a-z0-9_]{0,31}$/.test(key); }

  async function request(url, signal, method) {
    const response = await fetch(url, { signal, method, credentials: "same-origin" });
    if (!response.ok) {
      const error = new Error("Companion request failed");
      error.status = response.status;
      throw error;
    }
    return response;
  }

  async function decodeVrm(info, signal) {
    const path = base + "/" + encodeURIComponent(info.id);
    const rev = "?rev=" + encodeURIComponent(info.rev);
    const manifest = await (await request(path + "/pack.json" + rev, signal)).json();
    if (manifest.schema !== "ws-companion-vrm/v1" || manifest.id !== info.id || !vrmModel(manifest.model)) {
      throw new Error("Invalid VRM companion manifest");
    }
    const animations = Object.create(null);
    if (manifest.animations && typeof manifest.animations === "object" && !Array.isArray(manifest.animations)) {
      for (const [key, file] of Object.entries(manifest.animations)) {
        if (vrmaFile(file)) animations[key] = file;
      }
    }
    const expressionMap = manifest.expressionMap && typeof manifest.expressionMap === "object" && !Array.isArray(manifest.expressionMap)
      ? manifest.expressionMap : Object.create(null);
    const normalizeEntry = (raw, keyFallback) => {
      if (!raw || typeof raw !== "object") return null;
      const key = clipKeyId(raw.key) ? raw.key : (clipKeyId(keyFallback) ? keyFallback : "");
      if (!key) return null;
      const kind = raw.kind === "vrma" ? "vrma" : "clip";
      const file = clipRelFile(raw.file) ? raw.file : ("clips/" + key + (kind === "vrma" ? ".vrma" : ".clip.json"));
      return {
        key,
        kind,
        file,
        description: typeof raw.description === "string" ? raw.description : "",
        expression: typeof raw.expression === "string" ? raw.expression : "",
        prop: typeof raw.prop === "string" ? raw.prop : "",
        expose: raw.expose_to_agent === true,
        loop: typeof raw.loop === "boolean" ? raw.loop : undefined,
        duration_s: Number.isFinite(raw.duration_s) ? raw.duration_s : undefined
      };
    };
    const sentinels = Object.create(null);
    if (manifest.sentinels && typeof manifest.sentinels === "object" && !Array.isArray(manifest.sentinels)) {
      for (const [key, raw] of Object.entries(manifest.sentinels)) {
        const entry = normalizeEntry(raw, key);
        if (entry) sentinels[key] = entry;
      }
    }
    const actions = [];
    const actionMap = Object.create(null);
    if (Array.isArray(manifest.actions)) {
      for (const raw of manifest.actions) {
        const entry = normalizeEntry(raw, "");
        if (entry && !Object.hasOwn(actionMap, entry.key)) {
          actions.push(entry);
          actionMap[entry.key] = entry;
        }
      }
    }
    const calibration = manifest.calibration && typeof manifest.calibration === "object" && !Array.isArray(manifest.calibration)
      ? manifest.calibration : null;
    const clipWarnings = Array.isArray(info.clipWarnings) ? info.clipWarnings.slice() : [];
    return {
      id: info.id,
      rev: info.rev,
      renderer: "vrm",
      manifest,
      modelFile: manifest.model,
      modelUrl: path + "/assets/" + encodeURIComponent(manifest.model) + rev,
      expressionMap,
      animations,
      sentinels,
      actions,
      actionMap,
      calibration,
      clipWarnings
    };
  }

  // fetchPackClip fetches a clip file (.clip.json or .vrma) from /clips/<basename>
  // keyed on pack.rev, with one 409 stale-revision retry matching fetchPackAsset.
  async function fetchPackClip(pack, file, signal) {
    const basename = String(file || "").replace(/^clips\//, "");
    const clipPath = base + "/" + encodeURIComponent(pack.id) + "/clips/" + encodeURIComponent(basename);
    let rev = pack.rev || "";
    const urlFor = r => clipPath + "?rev=" + encodeURIComponent(r);
    let response = await fetch(urlFor(rev), { signal, credentials: "same-origin" });
    if (response.status === 409) {
      let nextRev = response.headers?.get?.("X-Companion-Current-Rev") || "";
      try {
        const catalogResp = await fetch(base, { signal, credentials: "same-origin" });
        if (catalogResp.ok) {
          const catalog = await catalogResp.json();
          const info = Array.isArray(catalog?.packs) ? catalog.packs.find(p => p.id === pack.id) : null;
          if (info?.rev) nextRev = info.rev;
        }
      } catch (err) {
        if (signal?.aborted) throw err;
      }
      if (nextRev && nextRev !== rev) {
        rev = nextRev;
        pack.rev = nextRev;
        response = await fetch(urlFor(rev), { signal, credentials: "same-origin" });
      }
    }
    if (!response.ok) {
      const error = new Error("Companion clip request failed");
      error.status = response.status;
      throw error;
    }
    if (basename.endsWith(".clip.json")) {
      return { json: await response.json(), rev };
    }
    return { buffer: await response.arrayBuffer(), rev };
  }

  // fetchPackAsset fetches a binary VRM/VRMA asset keyed on pack.rev. On a
  // 409 (stale revision), it re-reads the catalog once to pick up the fresh
  // revision (or X-Companion-Current-Rev) and retries a single time.
  async function fetchPackAsset(pack, file, signal) {
    const assetPath = base + "/" + encodeURIComponent(pack.id) + "/assets/" + encodeURIComponent(file);
    let rev = pack.rev || "";
    const urlFor = r => assetPath + "?rev=" + encodeURIComponent(r);
    let response = await fetch(urlFor(rev), { signal, credentials: "same-origin" });
    if (response.status === 409) {
      let nextRev = response.headers?.get?.("X-Companion-Current-Rev") || "";
      try {
        const catalogResp = await fetch(base, { signal, credentials: "same-origin" });
        if (catalogResp.ok) {
          const catalog = await catalogResp.json();
          const info = Array.isArray(catalog?.packs) ? catalog.packs.find(p => p.id === pack.id) : null;
          if (info?.rev) nextRev = info.rev;
        }
      } catch (err) {
        if (signal?.aborted) throw err;
      }
      if (nextRev && nextRev !== rev) {
        rev = nextRev;
        pack.rev = nextRev;
        if (pack.modelFile === file) pack.modelUrl = urlFor(nextRev);
        response = await fetch(urlFor(rev), { signal, credentials: "same-origin" });
      }
    }
    if (!response.ok) {
      const error = new Error("Companion asset request failed");
      error.status = response.status;
      throw error;
    }
    return { buffer: await response.arrayBuffer(), rev };
  }

  function personaOf(persona) {
    if (!persona || typeof persona !== "object") return null;
    const text = value => typeof value === "string" ? value : "";
    const result = { name: text(persona.name), voice: text(persona.voice), quipLanguage: text(persona.quipLanguage) };
    return result.name || result.voice ? result : null;
  }

  function retryable(error) { return error.status === 409 || error.status === 404; }
  function query(selector, hints) {
    const params = new URLSearchParams();
    if (selector === "auto" && hints?.routeKind === "session") {
      if (hints.harness) params.set("harness", hints.harness);
      if (hints.model) params.set("model", hints.model);
    }
    return params.size ? "?" + params : "";
  }

  function packLoader(activate, failed) {
    let loadGen = 0, controller, wanted, current = null, initialized = false;

    function stop() {
      ++loadGen;
      controller?.abort();
      controller = null;
      wanted = null;
    }

    function activateEmpty() {
      if (current === null && initialized) return;
      if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("pack.activate", { site: current?.id || "", region: "", reason: "empty" });
      current = null;
      initialized = true;
      activate(null);
    }

    function load(selector, hints, force = false) {
      const normalized = typeof selector === "string" ? selector.trim() : "";
      const search = query(normalized, hints);
      const key = normalized + search;
      if (!force && key === wanted) return;
      stop();
      wanted = key;
      if (!normalized) {
        activateEmpty();
        return;
      }
      const gen = loadGen;
      controller = new AbortController();
      const signal = controller.signal;
      const start = () => { if (gen === loadGen) run().catch(() => {
        if (gen !== loadGen) return;
        wanted = null;
        failed();
      }); };
      if (!force && window.wsSessionAfterPaint) window.wsSessionAfterPaint(start);
      else start();

      async function run() {
        let attempts = 0;
        for (;;) {
          try {
            const catalog = await (await request(base + search, signal)).json();
            const packs = Array.isArray(catalog?.packs) ? catalog.packs : [];
            const vrmPacks = packs.filter(pack => pack && pack.renderer === "vrm");
            const autoId = catalog?.resolvedAuto?.packId || "";
            const info = normalized === "auto"
              ? ((autoId && vrmPacks.find(pack => pack.id === autoId)) || vrmPacks[0] || null)
              : (vrmPacks.find(pack => pack.id === normalized) || null);
            const id = info?.id || "";
            // T1 graceful degradation: empty selection, auto with no installed
            // VRM pack, or a legacy 2D / missing pack ID leaves the stage
            // cleanly empty with zero console errors or error toasts.
            if (!info?.rev) {
              if (gen !== loadGen) return;
              activateEmpty();
              return;
            }
            const candidate = current?.id === id && current.rev === info.rev
              ? current
              : await decodeVrm(info, signal);
            // The catalog carries the validated persona; the raw manifest is not trusted for it.
            candidate.persona = personaOf(info.persona);
            candidate.stateMachine = info.stateMachine && typeof info.stateMachine === "object" ? { ...info.stateMachine } : null;
            if (gen !== loadGen) return;
            if (candidate === current && initialized) return;
            if (window.WsJank?.mode?.() !== "none") window.WsJank?.crumb("pack.activate", { site: current?.id || "", region: candidate.id, event: candidate.rev, reason: force ? "refresh" : "selection" });
            current = candidate;
            initialized = true;
            activate(candidate);
            return;
          } catch (error) {
            if (gen !== loadGen) return;
            if (retryable(error) && attempts++ < 2) continue;
            throw error;
          }
        }
      }
    }

    return {
      load, stop,
      reload(signal) { return request(base + "/reload", signal, "POST"); },
      dispose() {
        stop();
        current = null;
        initialized = false;
      }
    };
  }

  // levelOf is the one resolver of the companion activation level every
  // frontend consumer reads (the shell host, the focus reporter): the config's
  // level when it is one of the three, else the legacy enabled flag (on reads
  // as avatar), so an older daemon that sends no level keeps its meaning.
  const LEVELS = new Set(["off", "messenger", "avatar"]);
  function levelOf(config) {
    if (!config || typeof config !== "object") return "off";
    if (LEVELS.has(config.level)) return config.level;
    return config.enabled === true ? "avatar" : "off";
  }

  window.WsCompanion = Object.assign(window.WsCompanion || {}, { own, packLoader, fetchPackAsset, fetchPackClip, levelOf });
})();
