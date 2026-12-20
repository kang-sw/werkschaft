(function (C) {
  "use strict";

  // Host seam shared with Studio. deps: getThree(), getScene(), getCamera(),
  // anchorInto(name, outPos, outQuat) -> bool, getPack(), wake?(), getOwner?(),
  // onSpawnLifecycle?(event) — actual placed/released notifications (replay).
  // Owner is null (TTL-owned) or a token function. Capture its token on the first
  // frame after arrival; a later unequal token despawns with a fade <= 150 ms.
  // A captured null is TTL-owned. getOwner supplies the script's declared mixer
  // base identity, independent of a directed overlay; omitted means TTL-owned.
  //
  // Renderer. One instance table keyed by spawn id, or "pop:<id>" for pop().
  // A spawn or pop with a live key replaces it. Caps: 8 stickers and 4 presets.
  // Overflow evicts the oldest of that kind. Each instance is one pooled
  // THREE.Sprite (sizeAttenuation) with its own quad geometry. Stickers use the
  // pack texture. Presets use a tile of the shared atlas
  // (dashboard-companion-vrm-spawn-atlas.js). Anchors resolve every frame only
  // through deps.anchorInto into preallocated vectors. An unresolved anchor hides
  // its instance and warns once per instance.
  // Sticker pivot [u, v] maps straight to Sprite.center (UV space, origin
  // bottom-left). Preset pivots sit at the tail tip.
  // Power cadence: animating() is true while a preset bubble is live or any
  // instance is fading, so the stage requests frames for at most a TTL (10 s).
  // Static stickers ride the stage tick. Reduced motion, read once and on change,
  // shows everything static for its TTL with no pop-in, float or fade, and
  // animating() stays false.
  const A = C.vrmSpawnAtlas;
  const CAPS = { sticker: 8, preset: 4 };
  const FADE_MS = 150, POP_MS = 200, POP_ALPHA_MS = 80, PEAK = 1.16, PEAK_AT = 0.65;
  const PRESET_SIZE_M = 0.16, FLOAT_RATIO = 0.4, HOLD = 0.45, TOP = 1000;
  const CUE_TTL = 1200, DEFAULT_TTL = 2000, CUE_SCALE = 0.75, FALLBACK = "head#top";
  const HELD = 2;
  const ANCHOR = /^[A-Za-z][A-Za-z0-9_]{0,47}(#[a-z][a-z0-9_]{0,31})?$/;
  const ALIASES = { head: "head#top", side: "head#side", laptop: "laptop#top" };
  const QUAD_UV = [0, 0, 1, 0, 1, 1, 0, 1];
  const noRaycast = () => {};

  function clamp(v, lo, hi, d) { return typeof v === "number" && Number.isFinite(v) ? Math.min(hi, Math.max(lo, v)) : d; }
  function anchorName(v) { return typeof v === "string" && v !== "camera" && ANCHOR.test(v); }
  function isPreset(id) { return !!A && A.PRESET_IDS.includes(id); }
  function defaultScale(assetId) { return isCue(assetId) ? CUE_SCALE : 1; }
  function isCue(id) { return !!A && A.GROUP1.includes(id); }
  // Elastic pop-in: 0 -> 1.16 at 65 % of 200 ms -> 1.0, then flat.
  function popScale(t) {
    if (!(t > 0)) return 0;
    if (t >= POP_MS) return 1;
    const p = t / POP_MS;
    if (p < PEAK_AT) { const k = 1 - p / PEAK_AT; return PEAK * (1 - k * k * k); }
    const k = (p - PEAK_AT) / (1 - PEAK_AT);
    return PEAK - (PEAK - 1) * k * k * (3 - 2 * k);
  }

  function create(deps) {
    deps = deps || {};
    // Cached once at creation (the stage passes a forwarding closure, so
    // registration stays dynamic there) — placement/release must not touch
    // deps again, keeping pop/frame renderer-seam-only.
    const spawnLifecycleHook = deps.onSpawnLifecycle;
    const pools = { sticker: [], preset: [] }, all = [];
    for (const kind of ["sticker", "preset"]) {
      for (let i = 0; i < CAPS[kind]; i++) {
        const slot = { kind, live: false, key: "", source: "", assetId: "", anchorA: "", anchorB: "",
          ox: 0, oy: 0, oz: 0, hasOffset: false, scale: 1, ttl: 0, age: 0, kill: -1, killReason: "", seq: 0, mixerSeq: null,
          owner: null, ownerState: 0, captured: null, tail: "center", tile: -1, sticker: null,
          sizeM: 0.08, pivotU: 0.5, pivotV: 0.5, layer: "scene", aspect: 1, dirty: true,
          resolved: false, warned: false, alpha: 0, k: 0, lift: 0,
          sprite: null, material: null, geometry: null, uv: null, uvAttr: null };
        pools[kind].push(slot); all.push(slot);
      }
    }
    const stats = { received: 0, pops: 0, drops: 0, evictions: 0, despawns: 0, ownerDespawns: 0,
      expirations: 0, clears: 0, resets: 0, loads: 0, loadFailures: 0, unresolvedWarnings: 0 };
    const cache = new Map();
    let cacheGen = "", abort = null, atlas = null, scratch = null, seq = 0, live = 0;
    let lastResolved = 0, lastUnresolved = 0, lastUnresolvedName = "", disposed = false, suspended = false;
    const mq = typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia("(prefers-reduced-motion: reduce)") : null;
    let reduced = !!mq?.matches;
    const onMotion = () => { reduced = !!mq?.matches; };
    mq?.addEventListener?.("change", onMotion);

    function three() { return deps.getThree?.() || null; }
    function ensureScratch() {
      if (scratch) return scratch;
      const T = three();
      if (!T?.Vector3 || !T?.Quaternion) return null;
      scratch = { pa: new T.Vector3(), qa: new T.Quaternion(), pb: new T.Vector3(), qb: new T.Quaternion(), off: new T.Vector3() };
      return scratch;
    }
    function resolvePair(a, b) {
      const s = scratch;
      if (!s || typeof deps.anchorInto !== "function" || !deps.anchorInto(a, s.pa, s.qa)) return false;
      if (!b) return true;
      if (!deps.anchorInto(b, s.pb, s.qb)) return false;
      s.pa.add(s.pb).multiplyScalar(0.5);
      return true;
    }

    // ---- sticker textures: one fetch per (pack id, rev, sticker id) ----
    function genOf(pack) { return pack ? String(pack.id) + "@" + String(pack.rev || "") : ""; }
    function syncGen() {
      const gen = genOf(deps.getPack?.());
      if (gen === cacheGen) return;
      flushStickers();
      cacheGen = gen;
    }
    function flushStickers() {
      abort?.abort();
      abort = null;
      for (const slot of pools.sticker) if (slot.live) release(slot, "pack-change");
      for (const entry of cache.values()) dropEntry(entry);
      cache.clear();
    }
    function dropEntry(entry) {
      entry.texture?.dispose();
      entry.texture = null;
      entry.image?.close?.();
      entry.image = null;
    }
    function stickerDef(id) {
      const map = deps.getPack?.()?.manifest?.stickers;
      if (!map || typeof map !== "object" || typeof id !== "string" || !Object.hasOwn(map, id)) return null;
      const def = map[id];
      return def && typeof def === "object" && typeof def.file === "string" && def.file ? def : null;
    }
    async function decode(buffer, file) {
      const type = /\.webp$/i.test(file) ? "image/webp" : "image/png";
      const blob = new Blob([buffer], { type });
      if (typeof createImageBitmap === "function") {
        // WebGL ignores UNPACK_FLIP_Y for ImageBitmap, so flip while decoding.
        return { image: await createImageBitmap(blob, { imageOrientation: "flipY", premultiplyAlpha: "none" }), flipY: false };
      }
      const url = URL.createObjectURL(blob);
      try {
        const img = new Image();
        img.src = url;
        await img.decode();
        return { image: img, flipY: true };
      } finally {
        URL.revokeObjectURL(url);
      }
    }
    function loadSticker(id, def) {
      const hit = cache.get(id);
      if (hit) return hit;
      const entry = { state: "loading", file: def.file, image: null, flipY: true, texture: null, aspect: 1, promise: null };
      cache.set(id, entry);
      const pack = deps.getPack?.();
      if (typeof C.fetchPackAsset !== "function" || !pack) { entry.state = "failed"; return entry; }
      if (!abort && typeof AbortController === "function") abort = new AbortController();
      stats.loads++;
      entry.promise = Promise.resolve()
        .then(() => C.fetchPackAsset(pack, def.file, abort?.signal))
        .then(res => decode(res.buffer, def.file))
        .then(out => {
          if (disposed || cache.get(id) !== entry) { out.image?.close?.(); return; }
          const w = out.image.width, h = out.image.height;
          entry.image = out.image;
          entry.flipY = out.flipY;
          entry.aspect = w > 0 && h > 0 ? w / h : 1;
          entry.state = "ready";
          if (live) deps.wake?.();
        })
        .catch(() => {
          if (cache.get(id) !== entry) return;
          entry.state = "failed";
          stats.loadFailures++;
        });
      return entry;
    }
    function stickerTexture(T, entry) {
      if (entry.texture) return entry.texture;
      if (!entry.image || !T.Texture) return null;
      const tex = new T.Texture(entry.image);
      tex.flipY = entry.flipY;
      if (T.SRGBColorSpace) tex.colorSpace = T.SRGBColorSpace;
      tex.needsUpdate = true;
      entry.texture = tex;
      return tex;
    }

    // ---- slots ----
    // Actual lifecycle notifications for replay reconciliation: a command
    // (mixer/intent) is not proof of placement, and TTL/owner/eviction
    // releases happen here, not in the mixer. seq carries the mixer entry
    // seq when present, else the stable per-placement counter (slot.seq,
    // also exposed as replaySeq/instanceSeq for legacy dedupe).
    function lifecycle(slot, type, reason) {
      if (typeof spawnLifecycleHook !== "function") return;
      const cb = spawnLifecycleHook;
      const event = { type, reason: reason || "", key: slot.key, id: slot.key, kind: slot.kind,
        source: slot.source, assetId: slot.assetId,
        anchor: slot.anchorB ? ["midpoint", slot.anchorA, slot.anchorB] : slot.anchorA || undefined,
        ttlMs: slot.ttl, seq: slot.mixerSeq ?? slot.seq, mixerSeq: slot.mixerSeq ?? null,
        replaySeq: slot.seq, instanceSeq: slot.seq };
      try { cb(event); } catch { /* a faulty observer must not break rendering */ }
    }
    function find(key) {
      for (let i = 0; i < all.length; i++) if (all[i].live && all[i].key === key) return all[i];
      return null;
    }
    function release(slot, reason) {
      if (!slot.live) return;
      slot.live = false;
      live--;
      lifecycle(slot, "released", reason || slot.killReason || "released");
      slot.owner = slot.captured = slot.sticker = null;
      slot.kill = -1;
      slot.killReason = "";
      slot.mixerSeq = null;
      if (slot.sprite) slot.sprite.visible = false;
    }
    function despawn(slot, reason) {
      if (!slot.live) return;
      if (reduced) release(slot, reason || "despawn");
      else if (slot.kill < 0) { slot.kill = FADE_MS; slot.killReason = reason || "despawn"; }
    }
    function allocate(kind) {
      const pool = pools[kind];
      let pick = null;
      for (let i = 0; i < pool.length; i++) {
        const slot = pool[i];
        if (!slot.live) return slot;
        if (!pick || slot.seq < pick.seq) pick = slot;
      }
      release(pick, "evicted");
      stats.evictions++;
      return pick;
    }
    function tailFor(id, a, b) {
      if (b) return "center";
      if (isCue(id) && a === "laptop#top") return "right";
      if (!isCue(id) && a === "head#side") return "left";
      return "center";
    }
    // spec: { key, source, assetId, def, a, b, offset, scale, ttl, owner }
    function place(spec) {
      let tile = -1;
      if (!spec.def) {
        if (!atlas) atlas = A.create();
        tile = atlas.ensure(spec.assetId, tailFor(spec.assetId, spec.a, spec.b));
        if (tile < 0) { stats.drops++; return null; }
      }
      const prev = find(spec.key);
      if (prev) release(prev, "replaced");
      const slot = allocate(spec.def ? "sticker" : "preset");
      slot.live = true;
      live++;
      slot.key = spec.key;
      slot.source = spec.source;
      slot.assetId = spec.assetId;
      slot.anchorA = spec.a;
      slot.anchorB = spec.b || "";
      const o = spec.offset;
      slot.hasOffset = Array.isArray(o) && o.length === 3;
      slot.ox = slot.hasOffset ? clamp(o[0], -0.5, 0.5, 0) : 0;
      slot.oy = slot.hasOffset ? clamp(o[1], -0.5, 0.5, 0) : 0;
      slot.oz = slot.hasOffset ? clamp(o[2], -0.5, 0.5, 0) : 0;
      slot.scale = clamp(spec.scale, 0.25, 4, 1);
      slot.ttl = clamp(spec.ttl, 100, 10000, DEFAULT_TTL);
      slot.age = 0;
      slot.kill = -1;
      slot.killReason = "";
      slot.seq = ++seq;
      slot.mixerSeq = Number.isSafeInteger(spec.mixerSeq) ? spec.mixerSeq : null;
      slot.owner = typeof spec.owner === "function" ? spec.owner : null;
      slot.captured = slot.owner ? slot.owner() ?? null : null;
      slot.ownerState = slot.captured === null ? 0 : HELD;
      slot.tail = tailFor(spec.assetId, spec.a, spec.b);
      slot.tile = tile;
      slot.dirty = true;
      slot.resolved = slot.warned = false;
      slot.alpha = slot.k = slot.lift = 0;
      if (spec.def) {
        const d = spec.def, pivot = Array.isArray(d.pivot) && d.pivot.length === 2 ? d.pivot : null;
        slot.sticker = loadSticker(spec.assetId, d);
        slot.sizeM = clamp(d.size_m, 0.01, 0.5, 0.08);
        slot.pivotU = clamp(pivot?.[0], 0, 1, 0.5);
        slot.pivotV = clamp(pivot?.[1], 0, 1, 0.5);
        slot.layer = d.layer === "overlay" ? "overlay" : "scene";
      } else {
        slot.sticker = null;
        slot.layer = "overlay";
      }
      if (slot.sprite) slot.sprite.visible = false;
      lifecycle(slot, "placed", "");
      return slot;
    }
    function parseAnchor(value) {
      if (anchorName(value)) return [value, ""];
      if (Array.isArray(value) && value.length === 3 && value[0] === "midpoint" && anchorName(value[1]) && anchorName(value[2])) return [value[1], value[2]];
      return null;
    }
    function accept(e, owner, source) {
      if (!e || typeof e !== "object" || typeof e.id !== "string" || !e.id) return false;
      stats.received++;
      if (e.action === "despawn") {
        const slot = find(e.id);
        if (slot) { despawn(slot, "despawn"); stats.despawns++; }
        return !!slot;
      }
      syncGen();
      const def = e.kind === "sticker" || e.kind === "particle" ? stickerDef(e.assetId) : null;
      const anchor = parseAnchor(e.anchor);
      if (!anchor || (!def && !(e.kind === "particle" && isPreset(e.assetId)))) { stats.drops++; return false; }
      return !!place({ key: e.id, source, assetId: e.assetId, def, a: anchor[0], b: anchor[1],
        offset: e.offset, scale: e.scale ?? defaultScale(e.assetId), ttl: e.ttlMs, owner,
        mixerSeq: Number.isSafeInteger(e.seq) ? e.seq : null });
    }

    function spawn(list, owner) {
      if (disposed || list == null) return;
      if (!Array.isArray(list)) list = [list];
      const token = typeof owner === "function" ? owner : null;
      let any = false;
      for (let i = 0; i < Math.min(4, list.length); i++) any = accept(list[i], token, "intent") || any;
      if (any) deps.wake?.();
    }
    function fromMixer(entry) {
      if (disposed) return;
      if (accept(entry, typeof deps.getOwner === "function" ? deps.getOwner : null, "mixer")) deps.wake?.();
    }
    // (2578): pack sticker first, then preset; aliases; per-group default;
    // head#top fallback; null before the clip rig resolves anything.
    function pop(spec) {
      if (disposed || !spec || typeof spec !== "object" || typeof spec.id !== "string") return null;
      const id = spec.id;
      syncGen();
      const def = stickerDef(id);
      if (!def && !isPreset(id)) return null;
      if (!ensureScratch()) return null;
      let at = spec.at;
      if (typeof at === "string" && Object.hasOwn(ALIASES, at)) at = ALIASES[at];
      if (at == null) at = isCue(id) ? "laptop#top" : "head#side";
      let anchor = parseAnchor(at);
      if (!anchor || !resolvePair(anchor[0], anchor[1])) {
        anchor = [FALLBACK, ""];
        if (!resolvePair(FALLBACK, "")) return null;
      }
      const key = "pop:" + id;
      const slot = place({ key, source: "pop", assetId: id, def, a: anchor[0], b: anchor[1], offset: null,
        scale: spec.scale ?? defaultScale(id), ttl: spec.ttlMs ?? (isCue(id) ? CUE_TTL : DEFAULT_TTL), owner: null });
      if (!slot) return null;
      stats.pops++;
      deps.wake?.();
      return key;
    }

    // ---- per-frame ----
    function ensureSprite(slot, T, scene) {
      if (!slot.sprite) {
        const g = new T.BufferGeometry();
        g.setAttribute("position", new T.BufferAttribute(new Float32Array([-0.5, -0.5, 0, 0.5, -0.5, 0, 0.5, 0.5, 0, -0.5, 0.5, 0]), 3));
        slot.uv = new Float32Array(QUAD_UV);
        slot.uvAttr = new T.BufferAttribute(slot.uv, 2);
        g.setAttribute("uv", slot.uvAttr);
        g.setIndex([0, 1, 2, 0, 2, 3]);
        slot.geometry = g;
        slot.material = new T.SpriteMaterial({ transparent: true, depthWrite: false, toneMapped: false, fog: false });
        slot.sprite = new T.Sprite(slot.material);
        slot.sprite.geometry = g;
        slot.sprite.name = "ws-companion-spawn";
        slot.sprite.raycast = noRaycast;
        slot.sprite.visible = false;
      }
      if (slot.sprite.parent !== scene) scene.add(slot.sprite);
    }
    function bindMap(material, tex) {
      if (material.map === tex) return;
      material.map = tex;
      material.needsUpdate = true;
    }
    function applyLook(slot, T) {
      const m = slot.material, sprite = slot.sprite;
      if (slot.sticker) {
        const entry = slot.sticker, tex = entry.state === "ready" ? stickerTexture(T, entry) : null;
        if (!tex) return false;
        bindMap(m, tex);
        slot.aspect = entry.aspect;
        for (let i = 0; i < 8; i++) slot.uv[i] = QUAD_UV[i];
        sprite.center.set(slot.pivotU, slot.pivotV);
      } else {
        const tex = atlas?.texture(T);
        if (!tex) return false;
        bindMap(m, tex);
        slot.aspect = 1;
        atlas.uvInto(slot.tile, slot.uv);
        const pivot = A.PIVOTS[slot.tail];
        sprite.center.set(pivot[0], pivot[1]);
      }
      slot.uvAttr.needsUpdate = true;
      const overlay = slot.layer === "overlay";
      m.depthTest = !overlay;
      sprite.renderOrder = overlay ? TOP : 0;
      slot.dirty = false;
      return true;
    }
    // force=true bypasses suspension: replay steps spawns explicitly via
    // frame(dt, true) while the live loop's frame(dt) is suspended.
    function frame(dtSec, force) {
      if (disposed || (suspended && !force)) return;
      if (!live) { lastResolved = lastUnresolved = 0; return; }
      const T = three(), scene = deps.getScene?.();
      if (!T || !scene || !ensureScratch()) return;
      const dt = clamp(dtSec * 1000, 0, 1000, 0), s = scratch;
      let resolved = 0, unresolved = 0;
      for (let i = 0; i < all.length; i++) {
        const slot = all[i];
        if (!slot.live) continue;
        slot.age += dt;
        if (slot.kill >= 0) {
          slot.kill -= reduced ? FADE_MS : dt;
          if (slot.kill <= 0) { release(slot, slot.killReason || "despawn"); continue; }
        } else if (slot.age >= slot.ttl) {
          release(slot, "expired"); stats.expirations++; continue;
        }
        if (slot.owner && slot.kill < 0) {
          if (slot.ownerState === HELD && (slot.owner() ?? null) !== slot.captured) {
            stats.ownerDespawns++;
            despawn(slot, "owner");
            if (!slot.live) continue;
          }
        }
        if (slot.sticker?.state === "failed") { stats.drops++; release(slot, "failed"); continue; }
        ensureSprite(slot, T, scene);
        const sprite = slot.sprite;
        if (!resolvePair(slot.anchorA, slot.anchorB)) {
          sprite.visible = false;
          slot.resolved = false;
          unresolved++;
          lastUnresolvedName = slot.anchorA;
          if (!slot.warned) {
            slot.warned = true;
            stats.unresolvedWarnings++;
            if (typeof console !== "undefined") console.warn?.("[companion] spawn anchor unresolved; instance hidden:", slot.key, slot.anchorA, slot.anchorB);
          }
          continue;
        }
        slot.resolved = true;
        resolved++;
        if (slot.dirty && !applyLook(slot, T)) { sprite.visible = false; continue; }
        const h = (slot.sticker ? slot.sizeM : PRESET_SIZE_M) * slot.scale;
        let alpha = 1, k = 1, lift = 0;
        if (!reduced) {
          const t = slot.age;
          if (slot.sticker) alpha = Math.min(1, (slot.ttl - t) / FADE_MS);
          else {
            const span = Math.max(1, slot.ttl - POP_MS), hold = POP_MS + HOLD * span;
            k = popScale(t);
            alpha = Math.min(1, t / POP_ALPHA_MS);
            if (t > hold) { const f = Math.min(1, (t - hold) / Math.max(1, slot.ttl - hold)); alpha *= 1 - f * f * (3 - 2 * f); }
            const fl = Math.min(1, Math.max(0, (t - POP_MS) / span));
            lift = FLOAT_RATIO * h * (1 - (1 - fl) * (1 - fl));
          }
          if (slot.kill >= 0) alpha *= slot.kill / FADE_MS;
        }
        sprite.position.copy(s.pa);
        if (slot.hasOffset) sprite.position.add(s.off.set(slot.ox, slot.oy, slot.oz).applyQuaternion(s.qa));
        sprite.position.y += lift;
        sprite.scale.set(h * slot.aspect * k, h * k, 1);
        slot.material.opacity = alpha;
        slot.alpha = alpha; slot.k = k; slot.lift = lift;
        sprite.visible = alpha > 0.001 && k > 0.001;
      }
      lastResolved = resolved;
      lastUnresolved = unresolved;
    }

    // ---- cleanup ----
    function clear(reason) {
      if (disposed) return;
      stats.clears++;
      // A hidden stage stops ticking, so a fade would freeze; drop instead.
      const hard = reduced || reason === "hide" || reason === "reset" || reason === "dispose";
      const hardReason = reason === "reset" ? "reset" : reason === "dispose" ? "dispose" : reason === "hide" ? "hide" : "clear";
      for (let i = 0; i < all.length; i++) if (all[i].live) hard ? release(all[i], hardReason) : despawn(all[i], "clear");
    }
    // Renderer dispose or context loss: drop instances and GPU copies. Objects
    // stay for reuse; three.js re-uploads them on the next render.
    function reset() {
      if (disposed) return;
      stats.resets++;
      for (const slot of all) {
        release(slot, "reset");
        slot.dirty = true;
        if (!slot.sprite) continue;
        slot.sprite.parent?.remove(slot.sprite);
        slot.geometry.dispose();
        slot.material.dispose();
      }
      for (const entry of cache.values()) entry.texture?.dispose();
      atlas?.releaseGpu();
    }
    function dispose() {
      if (disposed) return;
      reset();
      abort?.abort();
      abort = null;
      for (const entry of cache.values()) dropEntry(entry);
      cache.clear();
      for (const slot of all) {
        if (slot.material) slot.material.map = null;
        slot.sprite = slot.material = slot.geometry = slot.uv = slot.uvAttr = null;
      }
      atlas?.dispose();
      atlas = null;
      scratch = null;
      mq?.removeEventListener?.("change", onMotion);
      disposed = true;
    }
    function animating() {
      if (disposed || !live || reduced) return false;
      for (let i = 0; i < all.length; i++) {
        const slot = all[i];
        if (slot.live && (slot.kill >= 0 || !slot.sticker || slot.ttl - slot.age <= FADE_MS)) return true;
      }
      return false;
    }
    function debugState() {
      const instances = [];
      const count = { sticker: 0, preset: 0 };
      for (const slot of all) {
        if (!slot.live) continue;
        count[slot.kind]++;
        instances.push({ key: slot.key, kind: slot.kind, source: slot.source, assetId: slot.assetId,
          seq: slot.seq, mixerSeq: slot.mixerSeq, replaySeq: slot.seq,
          anchor: slot.anchorB ? ["midpoint", slot.anchorA, slot.anchorB] : slot.anchorA, tail: slot.kind === "preset" ? slot.tail : null,
          layer: slot.layer, ageMs: Math.round(slot.age), ttlMs: slot.ttl, fading: slot.kill >= 0,
          owner: slot.ownerState === HELD ? "held" : "ttl",
          resolved: slot.resolved, visible: !!slot.sprite?.visible, texture: slot.sticker ? slot.sticker.state : "atlas",
          opacity: slot.alpha, scale: slot.k, lift: slot.lift,
          position: slot.sprite ? [slot.sprite.position.x, slot.sprite.position.y, slot.sprite.position.z] : null });
      }
      let loading = 0, ready = 0, failed = 0;
      for (const entry of cache.values()) entry.state === "ready" ? ready++ : entry.state === "failed" ? failed++ : loading++;
      return { live, stickers: count.sticker, presets: count.preset, caps: { ...CAPS },
        ids: instances.map(i => i.key), instances,
        anchors: { resolved: lastResolved, unresolved: lastUnresolved, lastUnresolved: lastUnresolvedName },
        atlas: atlas ? atlas.stats() : { tiles: 0, bakes: 0, size: null },
        textures: { cached: cache.size, ready, loading, failed, gen: cacheGen },
        reducedMotion: reduced, animating: animating(), disposed, ...stats };
    }

    // Bounded readiness over active sticker textures: awaits in-flight
    // loads up to timeoutMs (default 2000) or an abort signal, then
    // classifies the still-active sticker ids. Expiry/abort never throws
    // and never cancels the underlying loads.
    async function ready(options) {
      const opts = options || {};
      const timeoutMs = clamp(opts.timeoutMs, 0, 30000, 2000);
      const signal = opts.signal || null;
      const classify = () => {
        const out = { ready: [], pending: [], failed: [] }, seen = new Set();
        for (let i = 0; i < all.length; i++) {
          const slot = all[i];
          if (!slot.live || !slot.sticker || seen.has(slot.assetId)) continue;
          seen.add(slot.assetId);
          const st = slot.sticker.state;
          (st === "ready" ? out.ready : st === "failed" ? out.failed : out.pending).push(slot.assetId);
        }
        return out;
      };
      if (disposed || signal?.aborted || timeoutMs <= 0) return classify();
      const waits = [], seenEntries = new Set();
      for (let i = 0; i < all.length; i++) {
        const entry = all[i].live ? all[i].sticker : null;
        if (entry && entry.state === "loading" && entry.promise && !seenEntries.has(entry)) {
          seenEntries.add(entry);
          waits.push(entry.promise.then(() => undefined, () => undefined));
        }
      }
      if (!waits.length) return classify();
      let timer = null, onAbort = null;
      try {
        const racers = [
          Promise.allSettled(waits),
          new Promise(resolve => { timer = setTimeout(() => resolve("timeout"), timeoutMs); }),
        ];
        if (signal) racers.push(new Promise(resolve => { onAbort = () => resolve("abort"); signal.addEventListener("abort", onAbort, { once: true }); }));
        await Promise.race(racers);
      } finally {
        if (timer !== null) clearTimeout(timer);
        if (onAbort) signal.removeEventListener?.("abort", onAbort);
      }
      return classify();
    }
    function setSuspended(on) { suspended = !!on; }

    return { spawn, fromMixer, pop, frame, clear, reset, animating, active: () => live > 0, dispose, debugState, ready, setSuspended };
  }
  C.vrmSpawn = { create, popScale };
})(window.WsCompanion);
