import { evaluateRuntimeBlend } from "./scenery/runtime-blend.ts";
import type { WeatherStatePayload } from "./scenery/types.ts";
import { activityLeaseFor, type ActivityLeaseHandle } from "./lib/activity-lease.ts";
import { layoutSchedulerFor, type LayoutTicket } from "./lib/layout-scheduler.ts";
import { skyProfileKey } from "./companion-stage/sky-adapter.ts";
import { palette } from "./companion-stage/palette.ts";
import { createRenderer, type Frame, type Preset } from "./companion-stage/renderer.ts";
import { createPackHost } from "./companion-stage/pack-host.ts";
import { canvasFrameCost } from "./shader-pack/canvas-frame-cost.ts";
import type { ShaderPackSource } from "./shader-pack/contract-types.ts";
import type { ShaderPackEngineEvent, ShaderPackLoadOutcome, ShaderPackPose } from "./shader-pack/engine-types.ts";
import { dueSlot } from "./companion-stage/cadence.ts";
import { frameHeight, isFixedWindowMode, projection, scrollElevation, toWindowMode, type WindowMode } from "./companion-stage/window-geometry.ts";

interface Options {
  bay: HTMLElement;
  canvas: HTMLCanvasElement;
  fallback: (enabled: boolean) => void;
  isIdle: () => boolean;
  activity: () => void;
  mode?: WindowMode;
  onVisibility?: (visible: boolean) => void;
}

export type StageScene = Preset | null;

export function mount({ bay, canvas, fallback, isIdle, activity, mode: initialMode, onVisibility }: Options, initial: StageScene) {
  const doc = bay.ownerDocument;
  const win = doc.defaultView ?? (typeof window !== "undefined" ? window : null);
  const leaseRegistry = activityLeaseFor(win);
  const layoutScheduler = layoutSchedulerFor(win);
  const LEASE_OWNER = "companion-stage-window";
  const motion = matchMedia("(prefers-reduced-motion: reduce)");
  const wide = matchMedia("(min-width: 1600px)");
  const lifetime = new AbortController();
  const options = { signal: lifetime.signal };
  let preset = initial;
  let weatherPayload: WeatherStatePayload | null = null;
  let weatherDirty = true, appliedSeed: number | undefined;
  let captureTime: number | null = null;
  let frames = 0;
  let wakeLease: ActivityLeaseHandle | null = null;
  let stageLease: ActivityLeaseHandle | null = null;
  let syncingInternal = false;
  let wakeReadTicket: LayoutTicket | null = null;
  let wakeWriteTicket: LayoutTicket | null = null;
  let listScrollOff: (() => void) | null = null;
  let listResizeOff: (() => void) | null = null;
  let listIntersectOff: (() => void) | null = null;
  const activeFPS = () => {
    if (!pack) return renderer?.needsActiveCadence?.() ? 30 : isIdle() ? 6 : 30;
    const c = pack.cadence();
    return c?.active ? c.fps : isIdle() ? (c ? c.fps : 6) : 30;
  };
  // Reduced motion holds a still frame, but a requested sky is only shown once it
  // is completely baked, so keep drawing until that bounded work has settled.
  const holdsStill = () => motion.matches && !pack?.stats()?.pending
    && !(pack ? pack.usesWeather() && pack.sky()?.busy() : renderer?.isTransitioning?.());
  Object.defineProperty(canvas, "__wsCompanionStageStats", {
    configurable: true,
    get: () => ({ frames, fpsMode: !lifetime.signal.aborted && visible && !overlayYielded && !lost && !unavailable && !pack?.quarantined() && !motion.matches ? activeFPS() : 0,
      idle: isIdle(), ambientPaused, preset, profileKey: renderer?.getProfileKey() ?? null,
      weatherActive: (pack ? pack.usesWeather() : skyProfileKey(preset!) !== null) && weatherPayload !== null,
      width: state.w, height: state.h, pack: pack?.pack() ?? null, shaderPack: pack?.stats() ?? null }),
  });
  let list: HTMLElement | null = null;
  let listListeners: AbortController | null = null;
  let intersection: IntersectionObserver | null = null;
  let gl: WebGL2RenderingContext | null = null;
  let renderer: ReturnType<typeof createRenderer> | null = null;
  let unavailable = false;
  let lost = false;
  let frame = 0;
  let timer = 0;
  let visible = false;
  let reportedVisible = false;
  let overlayYielded = false, pendingRebind = false;
  let updating = false;
  const AMBIENT_RESUME_MS = 180;
  let ambientPaused = false, ambientTimer = 0;
  function clearAmbientTimer() { if (ambientTimer) clearTimeout(ambientTimer); ambientTimer = 0; }
  function setAmbientPaused(paused: boolean) {
    paused = !!paused;
    if (paused === ambientPaused) return;
    ambientPaused = paused;
    renderer?.setAmbientPaused?.(paused);
    pack?.sky()?.setAmbientPaused?.(paused);
    accountFrames();
  }
  function resetAmbientPause() { clearAmbientTimer(); setAmbientPaused(false); }
  function pulseAmbientPause() {
    if (lifetime.signal.aborted || overlayYielded) return;
    if (!ambientPaused) setAmbientPaused(true);
    clearAmbientTimer();
    ambientTimer = window.setTimeout(() => {
      ambientTimer = 0;
      if (!lifetime.signal.aborted && !overlayYielded) setAmbientPaused(false);
      else accountFrames();
    }, AMBIENT_RESUME_MS);
    accountFrames();
  }
  function reportVisibility(next: boolean) {
    if (next === reportedVisible) return;
    reportedVisible = next;
    onVisibility?.(next);
  }
  let lastD = -1, lastElev = -1, lastScrollTop = 0;
  let lastDraw = -Infinity, slot = -Infinity, lastTimeBucket = -1, time = 0;
  let mode = toWindowMode(initialMode), fixed = isFixedWindowMode(mode);
  const scroll = { distance: 0, offset: 0, elevation: 0 };
  const state: Frame = {
    w: 1, h: 1, dpr: 1, y: 0, rows: 0, win: [1, 1, 0, 0],
    projection: [0, 0, 0, 0], time: 0, timeOfDay: 0, tp: palette(0),
  };
  const frameCostHook = canvasFrameCost(canvas);
  const pack = initial === null ? createPackHost(state, fallback, event => {
    if (event.type === "quarantine") {
      stop();
      cancelWakeJobs();
      visible = false;
      reportVisibility(false);
      syncLeases();
    }
    if (event.type === "committed") { weatherDirty = true; updateEnvironment(); }
  }, frameCostHook) : null;
  Object.defineProperty(canvas, "__wsShaderPackPose", {
    configurable: true,
    value: (pose: ShaderPackPose | null) => {
      if (!pack || lifetime.signal.aborted) return;
      captureTime = pose ? Number.isFinite(pose.time) ? pose.time! : state.time : null;
      weatherDirty = true;
      pack.pose(pose);
      stop();
      refresh(true);
    },
  });

  // A pinned window clips against its panel; the inline window against the list.
  function clipHost(current: HTMLElement) {
    return fixed ? bay.parentElement ?? current : current;
  }

  function accountFrames() {
    stageLease?.setResources({
      raf: (frame ? 1 : 0) + (scrollFrame ? 1 : 0),
      timers: (timer ? 1 : 0) + (ambientTimer ? 1 : 0),
    });
  }

  function cancelWakeJobs() {
    wakeReadTicket?.cancel();
    wakeReadTicket = null;
    wakeWriteTicket?.cancel();
    wakeWriteTicket = null;
  }

  function syncLeases() {
    if (!wakeLease && !stageLease) return;
    syncingInternal = true;
    try {
      wakeLease?.sync("internal");
      stageLease?.sync("internal");
    } finally {
      syncingInternal = false;
    }
  }

  function stop() {
    if (frame) cancelAnimationFrame(frame);
    if (timer) clearTimeout(timer);
    if (scrollFrame) cancelAnimationFrame(scrollFrame);
    scrollFrame = 0;
    scrollWake = false;
    frame = timer = 0;
    lastDraw = slot = -Infinity;
    accountFrames();
  }

  function measureGeometry() {
    let nextVisible = false;
    let changed = false;
    if (!lifetime.signal.aborted && list && !doc.hidden && (wide.matches || doc.documentElement.classList.contains("rail-open"))) {
      const pane = bay.getBoundingClientRect(), viewport = clipHost(list).getBoundingClientRect();
      if (pane.width && pane.height && viewport.height) {
        let dpr = Math.min(devicePixelRatio || 1, 1.25);
        dpr *= Math.min(1, Math.sqrt(2_100_000 / (pane.width * pane.height * dpr * dpr)));
        const w = Math.max(1, Math.round(pane.width * dpr)), h = Math.max(1, Math.round(pane.height * dpr));
        const bottom = Math.min(pane.bottom, fixed ? viewport.bottom : viewport.top + list.clientHeight);
        const top = Math.max(pane.top, viewport.top);
        if (bottom > top) {
          const y = Math.max(0, Math.ceil((pane.bottom - bottom) * dpr));
          const rows = Math.min(h, Math.floor((pane.bottom - top) * dpr + 0.001)) - y;
          nextVisible = rows > 0;
          if (nextVisible) {
            const scrollHeight = list.scrollHeight, clientHeight = list.clientHeight;
            const { offset: distance, elevation } = scrollElevation(scrollHeight, clientHeight, list.scrollTop, pane.height, fixed, scroll);
            changed = w !== state.w || h !== state.h || y !== state.y || rows !== state.rows ||
              Math.abs(distance - lastD) > 0.05 || Math.abs(elevation - lastElev) > 0.0001;
            state.w = w;
            state.h = h;
            state.dpr = dpr;
            state.y = y;
            state.rows = rows;
            state.win[0] = pane.width;
            const scale = frameHeight(pane.width, pane.height, fixed);
            state.win[1] = scale;
            state.win[2] = distance;
            state.win[3] = elevation;
            state.projection = projection(w / dpr, h / dpr, pane.width, scale, pack ? 0 : distance);
            if (pack) {
              const camera = pack.frame.camera;
              camera.distancePx = scroll.distance;
              camera.maxScrollPx = Math.max(0, scrollHeight - clientHeight);
              camera.frameHeightPx = state.win[1];
              camera.offsetPx = scroll.offset;
              camera.reducedMotion = motion.matches;
            }
          }
        }
      }
    }
    visible = nextVisible;
    return changed;
  }

  function measure() {
    const changed = measureGeometry();
    reportVisibility(visible);
    return changed;
  }

  function updateEnvironment() {
    const interval = motion.matches ? 60000 : 1000;
    const bucket = Math.floor(Date.now() / interval) * interval;
    if (bucket !== lastTimeBucket || weatherDirty) {
      const local = new Date(bucket);
      state.timeOfDay = local.getHours() + local.getMinutes() / 60 + local.getSeconds() / 3600;
      if (pack) {
        const season = weatherPayload?.season;
        pack.frame.season = season ? ["spring", "summer", "autumn", "winter"].indexOf(season)
          : Math.floor(((local.getMonth() + 10) % 12) / 3);
      }
      if (pack || skyProfileKey(preset!) === null) state.tp = palette(state.timeOfDay);
      const weather = pack ? pack.usesWeather() ? pack.sky() : null : skyProfileKey(preset!) !== null ? renderer : null;
      if (weather) {
        const blend = evaluateRuntimeBlend(local, captureTime ?? time, weatherPayload);
        if (weatherDirty || appliedSeed !== blend.seed) {
          weather.applyWeatherState({ ...blend.weatherState, seed: blend.seed, archetype: blend.archetype });
          appliedSeed = blend.seed;
        }
        weather.setRuntimeBlend(blend);
      }
      weatherDirty = false;
      lastTimeBucket = bucket;
    }
  }

  function render(now: number) {
    if (!visible || overlayYielded || lost || unavailable || pack?.quarantined()) return;
    try {
      if (pack) {
        gl ??= canvas.getContext("webgl2", { alpha: false, antialias: true, depth: true });
        if (!gl) throw new Error("WebGL2 unavailable");
        pack.ensure(gl);
        pack.sky()?.setAmbientPaused?.(ambientPaused);
      } else if (!renderer) {
        gl ??= canvas.getContext("webgl2", { alpha: false, antialias: true, depth: true });
        if (!gl) throw new Error("WebGL2 unavailable");
        renderer = createRenderer(gl);
        renderer.setAmbientPaused?.(ambientPaused);
        lastTimeBucket = -1;
        weatherDirty = true;
        fallback(false);
      }
      if (canvas.width !== state.w) canvas.width = state.w;
      if (canvas.height !== state.h) canvas.height = state.h;
      updateEnvironment();
      if (Number.isFinite(lastDraw)) time += Math.min(200, Math.max(0, now - lastDraw)) / 1000;
      state.time = captureTime ?? (motion.matches ? 0 : time);
      if (pack) pack.render();
      else renderer!.render(preset!, state);
      frames++;
      lastDraw = now;
      lastD = state.win[2];
      lastElev = state.win[3];
    } catch (error) {
      // A context lost during allocation can recover via webglcontextrestored.
      unavailable = !gl?.isContextLost();
      renderer?.dispose();
      renderer = null;
      pack?.dispose();
      if (unavailable && gl) console.warn("Companion stage rendering failed", error);
      fallback(true);
    }
  }

  function tick(now: number) {
    frame = 0;
    accountFrames();
    const due = dueSlot(slot, now, 1000 / activeFPS());
    if (due !== null) { slot = due; render(now); }
    schedule();
  }

  function schedule() {
    if (lifetime.signal.aborted || !visible || overlayYielded || lost || unavailable || pack?.quarantined() || frame || timer) return;
    // Parallel compilation only advances when the engine renders. Poll it at
    // the active cadence even when reduced motion otherwise holds a still frame.
    if (holdsStill()) {
      timer = window.setTimeout(() => {
        timer = 0;
        accountFrames();
        render(performance.now());
        schedule();
      }, 60000 - Date.now() % 60000);
    } else {
      const remaining = 1000 / activeFPS() - (performance.now() - slot);
      if (remaining <= 0) frame = requestAnimationFrame(tick);
      else timer = window.setTimeout(() => {
        timer = 0;
        accountFrames();
        frame = requestAnimationFrame(tick);
        accountFrames();
      }, remaining);
    }
    accountFrames();
  }

  function refresh(force = false) {
    if (lifetime.signal.aborted) return;
    updating = true;
    try {
      if (overlayYielded) { stop(); syncLeases(); return; }
      const changed = measure();
      if (!visible) {
        stop();
        syncLeases();
        return;
      }
      syncLeases();
      if (changed || force || lastDraw === -Infinity) {
        render(performance.now());
        slot = lastDraw;
        if (unavailable || lost || pack?.quarantined()) {
          stop();
          visible = false;
          reportVisibility(false);
          syncLeases();
          return;
        }
      }
      schedule();
    } finally {
      updating = false;
    }
  }

  function scheduleWakeMeasure() {
    if (lifetime.signal.aborted || overlayYielded) return;
    if (!layoutScheduler) {
      refresh(true);
      return;
    }
    wakeReadTicket?.cancel();
    wakeReadTicket = layoutScheduler.readPhase(() => {
      wakeReadTicket = null;
      if (lifetime.signal.aborted || overlayYielded || doc.hidden || !list || lost || unavailable || pack?.quarantined()) return;
      const changed = measureGeometry();
      wakeWriteTicket?.cancel();
      wakeWriteTicket = layoutScheduler.writePhase(() => {
        wakeWriteTicket = null;
        if (lifetime.signal.aborted || overlayYielded) return;
        updating = true;
        try {
          reportVisibility(visible);
          syncLeases();
          if (!visible) {
            stop();
            return;
          }
          if (changed || lastDraw === -Infinity) {
            render(performance.now());
            slot = lastDraw;
            if (unavailable || lost || pack?.quarantined()) {
              stop();
              visible = false;
              reportVisibility(false);
              syncLeases();
              return;
            }
          }
          schedule();
        } finally {
          updating = false;
        }
      }, { owner: LEASE_OWNER, key: "wake-apply" });
    }, { owner: LEASE_OWNER, key: "wake-measure" });
  }

  // Scroll events arrive at the input rate (120Hz+). The measurement and draw
  // are coalesced into one animation frame; the altitude is read from scrollTop
  // inside that frame, so parity with the list is unchanged. Draws stay at least
  // MIN_SCROLL_DRAW_MS apart, capping a 120Hz display near 70 draws per second.
  const MIN_SCROLL_DRAW_MS = 14;
  let scrollFrame = 0, scrollWake = false;
  function scrollTick(now: number) {
    scrollFrame = 0;
    accountFrames();
    if (lifetime.signal.aborted) return;
    if (Number.isFinite(lastDraw) && now - lastDraw < MIN_SCROLL_DRAW_MS) {
      scrollFrame = requestAnimationFrame(scrollTick);
      accountFrames();
      return;
    }
    const wake = scrollWake;
    scrollWake = false;
    if (wake) stop();
    refresh(wake);
  }
  function onScroll() {
    if (lifetime.signal.aborted || overlayYielded || doc.hidden || lost || unavailable || pack?.quarantined()) return;
    if (list && list.scrollTop !== lastScrollTop) {
      lastScrollTop = list.scrollTop;
      if (isIdle()) scrollWake = true;
      activity();
      pulseAmbientPause();
    }
    if (!scrollFrame) {
      scrollFrame = requestAnimationFrame(scrollTick);
      accountFrames();
    }
  }
  const INPUT_EVENTS = ["pointermove", "pointerdown", "keydown", "wheel", "touchstart"];
  function onUserInput() {
    if (lifetime.signal.aborted || overlayYielded || doc.hidden || lost || unavailable || pack?.quarantined()) return;
    activity();
    if (visible) pulseAmbientPause();
  }

  const size = new ResizeObserver(() => refresh());
  let drawerOpen = doc.documentElement.classList.contains("rail-open");
  const railClass = new MutationObserver(() => {
    const open = doc.documentElement.classList.contains("rail-open");
    if (open === drawerOpen) return;
    drawerOpen = open;
    refresh();
  });
  if (leaseRegistry) {
    wakeLease = leaseRegistry.register({
      owner: LEASE_OWNER,
      surface: "wake",
      releaseCondition: "hidden, unbound, lost, unavailable, quarantined, or disposed",
      deferSync: true,
      cancelScheduler: true,
      isActive: () => !lifetime.signal.aborted && !!list && !overlayYielded && !lost && !unavailable && !pack?.quarantined(),
      onSuspend() {
        cancelWakeJobs();
        stop();
        resetAmbientPause();
      },
      onActive() {
        if (syncingInternal) return;
        stop();
        scheduleWakeMeasure();
      },
    });
    stageLease = leaseRegistry.register({
      owner: LEASE_OWNER,
      surface: "stage",
      releaseCondition: "hidden, inactive, lost, unavailable, quarantined, or disposed",
      deferSync: true,
      cancelScheduler: true,
      isActive: () => !lifetime.signal.aborted && visible && !overlayYielded && !lost && !unavailable && !pack?.quarantined(),
      onSuspend() {
        cancelWakeJobs();
        visible = false;
        reportVisibility(false);
        stop();
        resetAmbientPause();
      },
    });
    wakeLease.observe(size, bay);
    wakeLease.observe(railClass, doc.documentElement, { attributes: true, attributeFilter: ["class"] });
    wakeLease.addListener(wide, "change", () => refresh());
    stageLease.addListener(motion, "change", () => { stop(); refresh(true); });
    for (const type of INPUT_EVENTS) wakeLease.addListener(doc, type, onUserInput, { capture: true, passive: true });
  } else {
    size.observe(bay);
    railClass.observe(doc.documentElement, { attributes: true, attributeFilter: ["class"] });
    doc.addEventListener("visibilitychange", () => refresh(true), options);
    wide.addEventListener("change", () => refresh(), options);
    motion.addEventListener("change", () => { stop(); refresh(true); }, options);
    for (const type of INPUT_EVENTS) doc.addEventListener(type, onUserInput, { ...options, capture: true, passive: true });
  }
  canvas.addEventListener("webglcontextlost", (event) => {
    event.preventDefault();
    resetAmbientPause();
    lost = true;
    visible = false;
    reportVisibility(false);
    pack?.onContextLost();
    renderer?.dispose();
    renderer = null;
    stop();
    cancelWakeJobs();
    syncLeases();
    fallback(true);
  }, options);
  canvas.addEventListener("webglcontextrestored", () => {
    lost = false;
    unavailable = false;
    pack?.onContextRestored();
    if (pack && !pack.quarantined() && pack.stats()?.rev) fallback(false);
    stop();
    syncLeases();
    scheduleWakeMeasure();
  }, options);

  function bind(next: HTMLElement | null) {
    if (next === list) return;
    stop();
    cancelWakeJobs();
    listScrollOff?.(); listScrollOff = null;
    listResizeOff?.(); listResizeOff = null;
    listIntersectOff?.(); listIntersectOff = null;
    intersection?.disconnect();
    intersection = null;
    listListeners?.abort();
    listListeners = null;
    if (list && !wakeLease) size.unobserve(list);
    list = next;
    if (list) {
      const current = list;
      listListeners = new AbortController();
      lastScrollTop = current.scrollTop;
      if (wakeLease) {
        listScrollOff = wakeLease.addListener(current, "scroll", onScroll, { passive: true });
        listResizeOff = wakeLease.observe(size, current);
      } else {
        current.addEventListener("scroll", onScroll, { passive: true, signal: listListeners.signal });
        size.observe(current);
      }
      intersection = new IntersectionObserver(() => {
        if (list === current) refresh();
      }, { root: clipHost(current) });
      if (wakeLease) listIntersectOff = wakeLease.observe(intersection, bay);
      else intersection.observe(bay);
    }
    syncLeases();
    refresh(true);
  }

  // Callers move the bay first. Crossing inline <-> pinned rebuilds the observers
  // for the new clip root; the GL context always survives.
  function setOptions(options: { mode?: WindowMode }) {
    if (lifetime.signal.aborted || options.mode === undefined) return;
    const next = toWindowMode(options.mode);
    if (next === mode) return;
    const crossed = isFixedWindowMode(next) !== fixed;
    mode = next;
    fixed = isFixedWindowMode(next);
    if (overlayYielded) { if (crossed && list) pendingRebind = true; return; }
    if (crossed && list) {
      const current = list;
      bind(null);
      bind(current);
    } else refresh(true);
  }

  return {
    bind,
    refresh,
    setOptions,
    isVisible: () => visible,
    setShaderPack(source: ShaderPackSource | null): Promise<ShaderPackLoadOutcome | null> {
      if (!pack || lifetime.signal.aborted) return Promise.resolve(null);
      const outcome = pack.setShaderPack(source);
      stop();
      refresh(true);
      return outcome;
    },
    onShaderPackEvent(listener: (event: ShaderPackEngineEvent) => void): () => void {
      return pack?.subscribe(listener) ?? (() => {});
    },
    clearQuarantine() {
      if (!pack || lifetime.signal.aborted) return;
      pack.clearQuarantine();
      syncLeases();
      refresh(true);
    },
    wake() {
      if (!visible || overlayYielded || motion.matches || lost || unavailable) return;
      pulseAmbientPause();
      stop();
      refresh(true);
    },
    applyWeatherState(payload: WeatherStatePayload | null): void {
      if (lifetime.signal.aborted) return;
      weatherPayload = payload === null ? null : { ...payload };
      weatherDirty = true;
      stop();
      if (updating) return;
      refresh(true);
    },
    setPreset(next: Preset) {
      if (lifetime.signal.aborted || pack || next === preset) return;
      preset = next;
      weatherDirty = true;
      lastTimeBucket = -1;
      stop();
      if (overlayYielded) return;
      renderer?.setPreset(next);
      refresh(true);
    },
    setOverlayYield(next: boolean) {
      next = !!next;
      if (lifetime.signal.aborted || next === overlayYielded) return;
      overlayYielded = next;
      if (overlayYielded) {
        resetAmbientPause();
        stop();
        cancelWakeJobs();
        visible = false;
        reportVisibility(false);
        syncLeases();
      } else {
        syncLeases();
        if (pendingRebind && list) {
          pendingRebind = false;
          const current = list;
          bind(null);
          bind(current);
        } else refresh(true);
      }
    },
    dispose() {
      visible = false;
      reportVisibility(false);
      resetAmbientPause();
      stop();
      cancelWakeJobs();
      lifetime.abort();
      wakeLease?.dispose("dispose");
      stageLease?.dispose("dispose");
      layoutScheduler?.cancelOwner(LEASE_OWNER);
      listListeners?.abort();
      intersection?.disconnect();
      size.disconnect();
      railClass.disconnect();
      renderer?.dispose();
      pack?.dispose();
      gl?.getExtension("WEBGL_lose_context")?.loseContext();
    },
  };
}
