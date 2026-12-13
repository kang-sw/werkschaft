import { isFixedWindowMode, scrollElevation, toWindowMode } from "../companion-stage/window-geometry.ts";
import { activityLeaseFor, type ActivityLeaseHandle } from "../lib/activity-lease.ts";
import { layoutSchedulerFor, type LayoutTicket } from "../lib/layout-scheduler.ts";
import type { Options, Initial, Handle, SceneInstance, Frame, BeforeRender, EngineApi, SceneId, Quality, Tod } from "./types.ts";
import { createEngine } from "./engine.ts";
import { createScheduler } from "./scheduler.ts";
import { QUALITY, pixelRatio, reflectionSize } from "./quality.ts";
import * as glsl from "./glsl.ts";
import * as geom from "./geom.ts";
import * as sky from "./sky.ts";
import * as particles from "./particles.ts";
import * as tod from "./tod.ts";
import { applyProjection, PORTRAIT_ASPECT, portraitFov } from "./projection.ts";
import { createResources, sceneResources, disposeObject, yieldBuild } from "./resources.ts";

declare global {
  interface Window { __wsCompanionSceneDebug?: { stylize?: number; tod?: string; timeOverride?: number } }
}
const isTod = (s: unknown): s is Tod => s === "auto" || s === "day" || s === "golden" || s === "blue";
const isQuality = (s: unknown): s is Quality => s === "low" || s === "balanced" || s === "high";
const isScene = (s: unknown): s is SceneId => s === "colosseum" || s === "moraine";
export { PORTRAIT_ASPECT, portraitFov };

export function mount(opts: Options, initial: Initial): Handle {
  const { THREE, bay, canvas } = opts, doc = bay.ownerDocument;
  const win = doc.defaultView ?? window;
  const leaseRegistry = activityLeaseFor(win);
  const layoutScheduler = layoutSchedulerFor(win);
  const LEASE_OWNER = "companion-scene";
  const motion = win.matchMedia("(prefers-reduced-motion: reduce)"), wide = win.matchMedia("(min-width: 1600px)");
  const lifetime = new AbortController(), listeners = { signal: lifetime.signal };
  const engine = createEngine(THREE, canvas, isQuality(initial.quality) ? initial.quality : "balanced");
  const engineApi: EngineApi = {
    glsl, geom, sky, particles, tod, shared: engine.shared,
    renderer: engine.renderer, size: engine.size, post: engine.post,
    get quality() { return engine.quality; }, get hdr() { return engine.hdr; },
    reflectionSize: (w, h, q = engine.quality) => reflectionSize(w, h, q),
    createRenderTarget: engine.createRenderTarget, releaseRenderTarget: engine.releaseRenderTarget,
    renderTo: engine.renderTo, createResources, sceneResources, disposeObject, yieldBuild,
  };
  let requestedView = typeof initial.view === "string" ? initial.view : "";
  let scrollTarget = 0, scrollCur = 0;
  let windowMode = toWindowMode(initial.mode), fixed = isFixedWindowMode(windowMode);
  const scrollOut = { distance: 0, offset: 0, elevation: 0 };
  let sceneId = initial.scene, mode = isTod(initial.tod) ? initial.tod : "auto";
  let scene: SceneInstance | null = null, fx: ReturnType<typeof particles.createParticles> | null = null;
  let build: AbortController | null = null, generation = 0;
  let list: HTMLElement | null = null, listEvents: AbortController | null = null;
  let intersection: IntersectionObserver | null = null, intersecting = true;
  let disposed = false, lost = false, unavailable = false, visible = false;
  let time = 0, lastTime = -Infinity, frames = 0, blend = 0;
  let width = 1, height = 1, px = 0, py = 0, tx = 0, ty = 0;
  let lightingActive = false, scrollDirty = false, clipped = false, offscreenCheck = 0;
  const clip = { x: 0, y: 0, w: 1, h: 1 };
  const camera = new THREE.PerspectiveCamera(26, 1, 0.05, 14000);
  camera.layers.enable(particles.FX_LAYER);
  const point = new THREE.Vector3(), target = new THREE.Vector3(), head = new THREE.Vector3();
  const sunScreen = new THREE.Vector3(), fwd = new THREE.Vector3(), studioSun = new THREE.Vector3(), lampPos = new THREE.Vector3();
  const snapshot = tod.createLightingSnapshot();
  const lamp = { pos: lampPos, color: [1, 1, 1] as [number, number, number], intensity: 1 };
  const lighting: tod.LightingInput = { preset: tod.DEFAULT_PRESETS.day, sun: studioSun, visibility: 1, lamp: null };
  const preset = tod.clonePreset(tod.DEFAULT_PRESETS.day);
  const frame: Frame = { dt: 0, time: 0, scroll: 0, view: requestedView, idle: false, reducedMotion: false, quality: engine.quality, camera, sunDir: engine.shared.uSunDir.value, preset };
  const before: BeforeRender = { ...frame, renderer: engine.renderer, engineApi };
  let wakeLease: ActivityLeaseHandle | null = null;
  let sceneLease: ActivityLeaseHandle | null = null;
  let syncingInternal = false;
  let wakeReadTicket: LayoutTicket | null = null;
  let wakeWriteTicket: LayoutTicket | null = null;
  let scrollReadTicket: LayoutTicket | null = null;
  let listScrollOff: (() => void) | null = null;
  let listResizeOff: (() => void) | null = null;
  let listIntersectOff: (() => void) | null = null;
  const activeRafs = new Set<number>(), activeTimers = new Set<number>();
  function accountFrames() {
    sceneLease?.setResources({
      raf: activeRafs.size + (offscreenCheck ? 1 : 0),
      timers: activeTimers.size,
    });
  }
  const scheduler = createScheduler({
    now: () => win.performance.now(),
    request: f => {
      const id = win.requestAnimationFrame(t => {
        activeRafs.delete(id);
        accountFrames();
        f(t);
      });
      activeRafs.add(id);
      accountFrames();
      return id;
    },
    cancel: id => {
      activeRafs.delete(id);
      win.cancelAnimationFrame(id);
      accountFrames();
    },
    timeout: (f, delay) => {
      const id = win.setTimeout(() => {
        activeTimers.delete(id);
        accountFrames();
        f();
      }, delay);
      activeTimers.add(id);
      accountFrames();
      return id;
    },
    clear: id => {
      activeTimers.delete(id);
      win.clearTimeout(id);
      accountFrames();
    },
  }, render, opts.isIdle);

  function clearLighting() {
    if (!lightingActive) return;
    lightingActive = false; opts.onLighting?.(null);
  }
  function cancelOffscreenCheck() {
    if (!offscreenCheck) return;
    win.cancelAnimationFrame(offscreenCheck);
    offscreenCheck = 0;
  }
  function cancelWakeJobs() {
    wakeReadTicket?.cancel(); wakeReadTicket = null;
    wakeWriteTicket?.cancel(); wakeWriteTicket = null;
    scrollReadTicket?.cancel(); scrollReadTicket = null;
  }
  function syncLeases() {
    if (!wakeLease && !sceneLease) return;
    syncingInternal = true;
    try {
      wakeLease?.sync("internal");
      sceneLease?.sync("internal");
    } finally {
      syncingInternal = false;
    }
  }
  function stop() {
    cancelOffscreenCheck();
    scheduler.stop();
    lastTime = -Infinity;
    clearLighting();
    accountFrames();
  }
  function readMeasure() {
    if (disposed || !list || lost || unavailable || doc.hidden || !intersecting || (!wide.matches && !doc.documentElement.classList.contains("rail-open"))) {
      return { visible: false, resizing: false, w: width, h: height, pr: engine.size.pr, changed: false };
    }
    const pane = bay.getBoundingClientRect(), viewport = clipHost(list).getBoundingClientRect();
    const clipBottom = fixed ? viewport.bottom : viewport.top + list.clientHeight;
    if (!pane.width || !pane.height || !viewport.height || pane.bottom <= viewport.top || pane.top >= clipBottom) {
      return { visible: false, resizing: false, w: width, h: height, pr: engine.size.pr, changed: false };
    }
    // Visible slice inside the clip viewport (CSS px, top-left origin in the bay).
    const sliceTop = Math.max(pane.top, viewport.top), sliceBottom = Math.min(pane.bottom, clipBottom);
    // The slice is full-width: only the vertical extent is clipped by the rail.
    clip.x = 0; clip.y = sliceTop - pane.top; clip.h = sliceBottom - sliceTop; clip.w = pane.width;
    clipped = clip.h < pane.height - 0.5;
    const pr = pixelRatio(win.devicePixelRatio || 1, engine.quality);
    if (doc.documentElement.hasAttribute?.("data-companion-resizing")) {
      return { visible: true, resizing: true, w: width, h: height, pr: engine.size.pr, changed: false };
    }
    const changed = width !== pane.width || height !== pane.height || pr !== engine.size.pr;
    return { visible: true, resizing: false, w: pane.width, h: pane.height, pr, changed };
  }
  function applyMeasure(measured: ReturnType<typeof readMeasure>) {
    visible = measured.visible;
    if (!measured.visible || measured.resizing) return false;
    width = measured.w; height = measured.h;
    if (measured.changed) {
      engine.setSize(width, height, measured.pr);
      camera.aspect = width / height; camera.updateProjectionMatrix();
      scene?.resize?.(engine.size, engine.quality);
    }
    return measured.changed;
  }
  function measure() {
    return applyMeasure(readMeasure());
  }
  function refresh(force = false) {
    const changed = measure();
    if (!visible || !scene) { stop(); syncLeases(); return; }
    syncLeases();
    scheduler.refresh(true, motion.matches, force || changed);
  }
  function scheduleWakeMeasure() {
    if (disposed) return;
    if (!layoutScheduler) {
      refresh(true);
      return;
    }
    wakeReadTicket?.cancel();
    wakeReadTicket = layoutScheduler.readPhase(() => {
      wakeReadTicket = null;
      if (disposed || !list || lost || unavailable || doc.hidden) return;
      const measured = readMeasure();
      wakeWriteTicket?.cancel();
      wakeWriteTicket = layoutScheduler.writePhase(() => {
        wakeWriteTicket = null;
        if (disposed) return;
        const changed = applyMeasure(measured);
        if (!visible || !scene) { stop(); syncLeases(); return; }
        syncLeases();
        scheduler.refresh(true, motion.matches, true || changed);
      }, { owner: LEASE_OWNER, key: "wake-apply" });
    }, { owner: LEASE_OWNER, key: "wake-measure" });
  }
  function render(now: number) {
    if (disposed || lost || unavailable || !visible || !scene) return;
    // visibilitychange normally handles this; guard races before the next event.
    if (doc.hidden) { visible = false; stop(); syncLeases(); return; }
    // A coalesced scroll draw re-measures once: visibility and the clip slice
    // move with scrollTop, while the altitude itself is read below every draw.
    if (scrollDirty) { scrollDirty = false; measure(); if (!visible) { stop(); syncLeases(); return; } }
    try {
      const idle = opts.isIdle(), reduced = motion.matches;
      const dt = Number.isFinite(lastTime) ? Math.min(0.2, Math.max(0, now - lastTime) / 1000) : 0;
      lastTime = now;
      if (!reduced) time += dt;
      const debug = win.__wsCompanionSceneDebug;
      const selected = isTod(debug?.tod) ? debug.tod : mode;
      const hour = typeof debug?.timeOverride === "number" ? debug.timeOverride : tod.localHour();
      const sampled = tod.sampleTod(selected, hour, scene.tod ?? tod.DEFAULT_PRESETS, preset);
      blend = sampled.blend;
      tod.applyTod(preset, engine.shared, engine.post, scene.hazeBase);
      const stylize = typeof debug?.stylize === "number" && Number.isFinite(debug.stylize) ? geom.clamp(debug.stylize, 0, 1) : 0.25;
      engine.shared.uStylize.value = engine.post.stylize = stylize;
      engine.shared.uTime.value = reduced ? 0 : time;
      scrollTarget = readScrollTarget();
      scrollCur = scrollTarget;
      frame.dt = reduced || idle ? 0 : dt; frame.time = reduced ? 0 : time;
      frame.idle = idle; frame.reducedMotion = reduced; frame.quality = engine.quality;
      frame.scroll = scrollCur; frame.view = requestedView;
      scene.update?.(frame);
      const follow = reduced ? 1 : Math.min(1, dt * 2.5);
      px += (tx - px) * follow; py += (ty - py) * follow;
      const pose = scene.pose, d = scene.dock, t = frame.time;
      const hy = reduced ? 0 : (Math.sin(t * 0.37) * 0.6 + Math.sin(t * 0.83) * 0.4) * 0.0022;
      const hp = reduced ? 0 : (Math.sin(t * 0.29 + 1.3) * 0.6 + Math.sin(t * 0.71) * 0.4) * 0.0015;
      const yaw = (pose?.yaw ?? 0) + px * 0.02 + hy, pitch = (pose?.pitch ?? 0) + py * 0.01 + hp;
      scene.anchor.updateWorldMatrix(true, false);
      point.set(Math.sin(yaw) * Math.cos(pitch) * d.dist, d.height + Math.sin(pitch) * d.dist, Math.cos(yaw) * Math.cos(pitch) * d.dist);
      target.set(0, d.height, 0);
      scene.anchor.localToWorld(point); scene.anchor.localToWorld(target);
      camera.position.copy(point); camera.lookAt(target);
      camera.far = scene.far;
      applyProjection(camera, pose?.fov ?? d.fov, scene.shiftRefAspect);
      camera.updateMatrixWorld(true);
      scene.sky?.update(camera);
      if (scene.sky) { scene.sky.uniforms.uCirrus.value = preset.cirrus; scene.sky.uniforms.uStars.value = preset.stars; }
      engine.renderer.info.reset();
      engine.updateShadows(scene.scene);
      fx?.update(camera, engine.size.H, scene.exclude?.() ?? null);
      const sun = engine.shared.uSunDir.value;
      camera.getWorldDirection(fwd);
      const facing = fwd.dot(sun);
      sunScreen.copy(camera.position).addScaledVector(sun, 1000).project(camera);
      engine.post.sunUV[0] = sunScreen.x * 0.5 + 0.5; engine.post.sunUV[1] = sunScreen.y * 0.5 + 0.5;
      engine.post.sunVis = facing > 0 ? (1 - geom.smoothstep(1, 1.6, Math.max(Math.abs(sunScreen.x), Math.abs(sunScreen.y)))) * geom.smoothstep(-0.02, 0.05, sun.y) * geom.smoothstep(0, 0.25, facing) : 0;
      Object.assign(before, frame);
      scene.beforeRender?.(before);
      engine.render(scene.scene, camera, reduced ? 0 : time, clipped ? clip : null);
      head.set(0, d.height + 0.09, 0); scene.anchor.localToWorld(head);
      studioSun.copy(sun).transformDirection(camera.matrixWorldInverse);
      lighting.preset = preset; lighting.visibility = scene.sunVisibility?.(head, sun) ?? 1;
      const L = scene.interiorLight;
      if (L) {
        L.parent.updateWorldMatrix(true, false); L.parent.localToWorld(lampPos.fromArray(L.local));
        lampPos.sub(head);
        const distance = Math.min(6, lampPos.length());
        lampPos.transformDirection(camera.matrixWorldInverse).multiplyScalar(distance); lampPos.y += 1.4;
        lamp.color = L.color; lamp.intensity = L.intensity ?? 1; lighting.lamp = lamp;
      } else lighting.lamp = null;
      opts.onLighting?.(tod.lightingSnapshot(lighting, snapshot)); lightingActive = true;
      frames++; opts.fallback(false);
    } catch (error) {
      lost = engine.gl.isContextLost(); unavailable = !lost;
      visible = false; stop(); cancelWakeJobs(); syncLeases(); opts.fallback(true);
      if (!lost) console.warn("Companion scene rendering failed", error);
    }
  }
  function disposeScene() {
    if (scene && fx) scene.scene.remove(fx.group);
    fx?.dispose(); fx = null;
    scene?.dispose(); scene = null;
    engine.setShadows([]);
  }
  async function loadScene(id: SceneId) {
    const ticket = ++generation;
    build?.abort(); build = new AbortController();
    const signal = build.signal;
    stop(); clearLighting(); disposeScene();
    opts.onLighting?.(null);
    try {
      const module = await opts.loadScene(id);
      if (signal.aborted || disposed || ticket !== generation) return;
      const created = await module.createScene({ THREE, engineApi, signal, quality: engine.quality, view: requestedView });
      if (signal.aborted || disposed || ticket !== generation) { created.dispose(); return; }
      created.setView?.(requestedView);
      scene = created;
      const density = QUALITY[engine.quality].particles;
      fx = particles.createParticles(THREE, engine.shared, { motes: Math.round(520 * density), petals: Math.round(180 * density) });
      fx.setStyle(scene.fx); scene.scene.add(fx.group);
      engine.setShadows(scene.cascades ?? []);
      scene.resize?.(engine.size, engine.quality);
      unavailable = false;
      refresh(true);
    } catch (error) {
      if (signal.aborted || disposed || ticket !== generation) return;
      disposeScene(); unavailable = true; stop(); cancelWakeJobs(); syncLeases(); opts.fallback(true); opts.onLighting?.(null);
      console.warn("Companion scene build failed", error);
    }
  }
  const size = new ResizeObserver(() => refresh());
  let drawerOpen = doc.documentElement.classList.contains("rail-open");
  const railClass = new MutationObserver(() => {
    const open = doc.documentElement.classList.contains("rail-open");
    if (!doc.documentElement.hasAttribute?.("data-companion-resizing")) refresh();
    if (open !== drawerOpen) { drawerOpen = open; refresh(); }
  });
  // The transparent avatar overlays the canvas, so observe the bay's parent as well.
  const pointerHost = bay.parentElement ?? bay;
  const onPointerMove = (event: PointerEvent) => {
    if (!visible || disposed || motion.matches) return;
    const pane = bay.getBoundingClientRect();
    tx = geom.clamp(((event.clientX - pane.left) / pane.width) * 2 - 1, -1, 1);
    ty = geom.clamp(-(((event.clientY - pane.top) / pane.height) * 2 - 1), -1, 1);
    const wasIdle = opts.isIdle();
    opts.activity();
    if (wasIdle) scheduler.wake();
  };
  const onPointerLeave = () => { tx = ty = 0; };
  if (leaseRegistry) {
    wakeLease = leaseRegistry.register({
      owner: LEASE_OWNER,
      surface: "wake",
      releaseCondition: "hidden, unbound, lost, unavailable, or disposed",
      deferSync: true,
      cancelScheduler: true,
      isActive: () => !disposed && !!list && !lost && !unavailable,
      onSuspend() {
        cancelWakeJobs();
        cancelOffscreenCheck();
        accountFrames();
      },
      onActive() {
        if (syncingInternal) return;
        lastTime = -Infinity;
        scheduleWakeMeasure();
      },
    });
    sceneLease = leaseRegistry.register({
      owner: LEASE_OWNER,
      surface: "scene",
      releaseCondition: "hidden, inactive, lost, unavailable, or disposed",
      deferSync: true,
      cancelScheduler: true,
      isActive: () => !disposed && !!list && !!scene && visible && !lost && !unavailable,
      onSuspend() {
        cancelWakeJobs();
        visible = false;
        tx = ty = 0;
        stop();
      },
    });
    wakeLease.observe(size, bay);
    wakeLease.observe(railClass, doc.documentElement, { attributes: true, attributeFilter: ["class", "data-companion-resizing"] });
    wakeLease.addListener(wide, "change", () => refresh());
    sceneLease.addListener(motion, "change", () => { stop(); refresh(true); });
    sceneLease.addListener(pointerHost, "pointermove", onPointerMove as EventListener, { passive: true });
    sceneLease.addListener(pointerHost, "pointerleave", onPointerLeave);
  } else {
    size.observe(bay);
    railClass.observe(doc.documentElement, { attributes: true, attributeFilter: ["class", "data-companion-resizing"] });
    doc.addEventListener("visibilitychange", () => refresh(true), listeners);
    wide.addEventListener("change", () => refresh(), listeners);
    motion.addEventListener("change", () => { stop(); refresh(true); }, listeners);
    pointerHost.addEventListener("pointermove", onPointerMove as EventListener, { passive: true, ...listeners });
    pointerHost.addEventListener("pointerleave", onPointerLeave, listeners);
  }
  canvas.addEventListener("webglcontextlost", event => {
    event.preventDefault(); lost = true; visible = false; stop(); cancelWakeJobs(); syncLeases(); opts.onLighting?.(null); opts.fallback(true);
  }, listeners);
  canvas.addEventListener("webglcontextrestored", () => {
    if (disposed) return;
    lost = unavailable = false; engine.restore(); scene?.resize?.(engine.size, engine.quality);
    lastTime = -Infinity; syncLeases(); scheduleWakeMeasure();
  }, listeners);

  // A pinned window clips against its panel; the inline window against the list.
  function clipHost(current: HTMLElement) {
    return fixed ? bay.parentElement ?? current : current;
  }
  function readScrollTarget() {
    return list ? scrollElevation(list.scrollHeight, list.clientHeight, list.scrollTop, height, fixed, scrollOut).elevation : 0;
  }
  // Read-phase job: one geometry read per frame, however many scroll events.
  function readScroll() {
    scrollReadTicket = null;
    if (disposed || doc.hidden || lost || unavailable) return;
    scrollTarget = scrollCur = readScrollTarget();
  }
  function bind(next: HTMLElement | null) {
    if (disposed || next === list) return;
    stop(); cancelWakeJobs();
    listScrollOff?.(); listScrollOff = null;
    listResizeOff?.(); listResizeOff = null;
    listIntersectOff?.(); listIntersectOff = null;
    intersection?.disconnect(); intersection = null;
    listEvents?.abort(); listEvents = null;
    if (list && !wakeLease) size.unobserve(list);
    list = next; intersecting = true;
    scrollTarget = scrollCur = readScrollTarget();
    if (list) {
      const current = list;
      listEvents = new AbortController();
      const onListScroll = () => {
        if (disposed || doc.hidden || lost || unavailable) return;
        // The listener only records intent. Altitude is read once per frame in
        // the shared read phase (and again by every draw); the GPU draw is
        // coalesced into one scheduler frame, so a 120Hz burst cannot force
        // 120 layout reads or 120 renders.
        if (layoutScheduler && !scrollReadTicket) scrollReadTicket = layoutScheduler.readPhase(readScroll, { owner: LEASE_OWNER, key: "scroll-read" });
        const wasIdle = opts.isIdle();
        opts.activity();
        scrollDirty = true;
        if (visible && scene) scheduler.poke(motion.matches);
        else if (!offscreenCheck) {
          // Not drawing: measuring per scroll event would force layout at the
          // input rate. One re-check per frame finds the bay coming back.
          offscreenCheck = win.requestAnimationFrame(() => { offscreenCheck = 0; accountFrames(); if (!disposed) refresh(); });
          accountFrames();
        }
        if (wasIdle) scheduler.wake();
      };
      if (wakeLease) listScrollOff = wakeLease.addListener(current, "scroll", onListScroll, { passive: true });
      else current.addEventListener("scroll", onListScroll, { passive: true, signal: listEvents.signal });
      if (wakeLease) listResizeOff = wakeLease.observe(size, current);
      else size.observe(current);
      intersection = new IntersectionObserver(entries => {
        if (list !== current) return;
        intersecting = entries.some(entry => entry.target === bay && entry.isIntersecting);
        refresh();
      }, { root: clipHost(current) });
      if (wakeLease) listIntersectOff = wakeLease.observe(intersection, bay);
      else intersection.observe(bay);
    }
    syncLeases();
    refresh(true);
  }
  if (isScene(sceneId)) void loadScene(sceneId);
  return {
    bind, refresh,
    wake() { if (!disposed && visible && !motion.matches && !lost && !unavailable) { stop(); refresh(true); } },
    setPreset(next) {
      if (disposed || !isScene(next) || next === sceneId) return;
      sceneId = next; unavailable = false; void loadScene(next);
    },
    setOptions(options) {
      if (disposed) return;
      let changed = false;
      if (options.mode !== undefined) {
        const next = toWindowMode(options.mode);
        if (next !== windowMode) {
          // Callers move the bay first. Crossing inline <-> pinned rebuilds the
          // observers for the new clip root; the GL context always survives.
          const crossed = isFixedWindowMode(next) !== fixed;
          windowMode = next; fixed = isFixedWindowMode(next);
          if (crossed && list) { const current = list; bind(null); bind(current); } else changed = true;
        }
      }
      if (typeof options.view === "string" && options.view !== requestedView) {
        requestedView = options.view;
        if (scene) {
          const switched = scene.setView?.(requestedView);
          if (switched !== false) {
            engine.setShadows(scene.cascades ?? []); engine.invalidateShadows(); changed = true;
          }
        }
      }
      if (isTod(options.tod) && options.tod !== mode) { mode = options.tod; engine.invalidateShadows(); changed = true; }
      if (isQuality(options.quality) && options.quality !== engine.quality) {
        engine.setQuality(options.quality); changed = true;
        // An unfinished build captured its old quality; restart it with the new tier.
        if (!scene) { void loadScene(sceneId); return; }
        if (fx) scene.scene.remove(fx.group);
        fx?.dispose();
        const density = QUALITY[engine.quality].particles;
        fx = particles.createParticles(THREE, engine.shared, { motes: Math.round(520 * density), petals: Math.round(180 * density) });
        fx.setStyle(scene.fx); scene.scene.add(fx.group);
        scene.resize?.(engine.size, engine.quality);
      }
      if (changed) refresh(true);
    },
    debugState() {
      const info = engine.renderer.info;
      return {
        scene: disposed ? null : sceneId, ready: !!scene && !disposed, quality: engine.quality, tod: mode, todBlend: blend, view: requestedView, scroll: scrollCur,
        fps: scheduler.fps, frames, shadowRenders: engine.shadowRenders, renderTargets: engine.renderTargets,
        geometries: disposed ? 0 : info.memory.geometries, textures: disposed ? 0 : info.memory.textures,
        programs: disposed ? 0 : info.programs?.length ?? 0, drawCalls: disposed ? 0 : info.render.calls, contextLost: lost,
      };
    },
    dispose() {
      if (disposed) return;
      disposed = true; visible = false; generation++; build?.abort(); stop(); cancelWakeJobs();
      wakeLease?.dispose("dispose"); sceneLease?.dispose("dispose");
      layoutScheduler?.cancelOwner(LEASE_OWNER);
      lifetime.abort(); listEvents?.abort(); intersection?.disconnect(); size.disconnect(); railClass.disconnect();
      try { disposeScene(); } finally { engine.dispose(); opts.onLighting?.(null); list = null; }
    },
  };
}
