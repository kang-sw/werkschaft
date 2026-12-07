import { PackCamera } from "./camera.ts";
import { PackCadence } from "./cadence.ts";
import type { ShaderPackSource } from "./contract-types.ts";
import type { ShaderPackEngine, ShaderPackEngineEvent, ShaderPackEngineOptions, ShaderPackHostFrame,
  ShaderPackIssue, ShaderPackLoadOutcome, ShaderPackPose, ShaderPackSkySpec, ShaderPackStats } from "./engine-types.ts";
import { QUALITY_VALUE } from "./engine-types.ts";
import { cameraInput, publishFrame, reusableLighting, updateLighting } from "./engine-frame.ts";
import { EngineLoadError, deletePrograms, makePlan, prepareLoad } from "./engine-load.ts";
import type { EngineProgram, PreparedLoad } from "./engine-load.ts";
import { createPassExecutor, passInputOverflow } from "./engine-passes.ts";
import type { PassExecutionContext, PassExecutor } from "./engine-passes.ts";
import { allocateResources, disposeResources, uploadPackTextures } from "./engine-resources.ts";
import type { EngineResources } from "./engine-resources.ts";
import type { ShaderPackFrameData, UniformLayout } from "./frame-data.ts";
import type { CompiledExpression } from "./expr.ts";
import { SignalBank } from "./signals.ts";
import { compileRevision } from "./programs.ts";
import type { PackQuality, PackTarget, TargetPlan } from "./targets.ts";
import { planTargets } from "./targets.ts";
import { createQualityGovernor } from "./governor.ts";
import { createFrameWatchdog } from "./watchdog.ts";
import type { SimStepInput } from "./sim/types.ts";
import { disposeSkySamplerTextures, forgetSkySamplerTextures, releaseSkySamplerTexturesSince, skySamplerCacheMarker } from "./sky-samplers.ts";

interface MipmapState { name: string; expression: CompiledExpression | boolean; dirty: boolean }
interface Revision {
  source: ShaderPackSource; programs: Map<string, EngineProgram>; layout: UniformLayout;
  resources: EngineResources; bank: SignalBank; camera: PackCamera; cadence: PackCadence;
  passes: PassExecutor[]; gates: Uint8Array; mipmaps: MipmapState[];
  simIndex: number;
  requestedWidth: number; requestedHeight: number;
  reads: number[][];
  context: PassExecutionContext; skySpec: ShaderPackSkySpec | null;
}
interface Pending { load: PreparedLoad; resolve: (result: ShaderPackLoadOutcome) => void; rebuild?: boolean }

/** Internal integration point for the governor/watchdog; the slot host contract
 * remains ShaderPackEngine. Observers run after the clean-state boundary. */
export interface ShaderPackEngineInternals {
  setQuality(level: PackQuality): TargetPlan | null;
  quarantine(reason: "slow-frames" | "context-loss"): void;
  readonly contextLosses: number;
  observeFrames(listener: (milliseconds: number) => void): () => void;
}
const internals = new WeakMap<ShaderPackEngine, ShaderPackEngineInternals>();
export function shaderPackEngineInternals(engine: ShaderPackEngine): ShaderPackEngineInternals {
  const hooks = internals.get(engine);
  if (!hooks) throw new Error("Unknown shader pack engine");
  return hooks;
}

function targetOf(pass: PassExecutor): string | null {
  const p = pass.spec;
  return "target" in p && p.target !== "screen" ? p.target ?? null : null;
}
function promotedMipmap(target: PackTarget): void {
  // PackTarget.current is the next writable surface after promotion. Generate
  // on the completed surface without changing the next frame's write cursor.
  if (target.spec.pingPong) target.swap();
  target.regenerateMipmap();
  if (target.spec.pingPong) target.swap();
}

/** Fetch-free engine; one owner for each GL resource and each transaction. */
export function createShaderPackEngine(gl: WebGL2RenderingContext, options: ShaderPackEngineOptions): ShaderPackEngine {
  const now = options.now ?? (() => performance.now()), sky = options.sky ?? null;
  let active: Revision | null = null, pending: Pending | null = null;
  let quality = options.quality ?? "balanced", lost = false, quarantined = false, disposed = false;
  let width = 1, height = 1, lastTime: number | null = null, heldPose: ShaderPackPose | null = null, heldTime = 0;
  let contextLosses = 0, skyNeedsRestore = false;
  const listeners = new Set<(event: ShaderPackEngineEvent) => void>();
  const frameObservers = new Set<(milliseconds: number) => void>();
  const cameraFrame = cameraInput(), lighting = reusableLighting();
  const simInput: SimStepInput = { camY: 0, dtSeconds: 0, timeSeconds: 0, width: 1, height: 1, hold: false };
  const pendingCadence = { active: true, fps: 30 };
  const stats: ShaderPackStats = { id: null, layer: null, rev: null, quality, scale: null, bytes: 0,
    frames: 0, passesRun: 0, drawCalls: 0, simPasses: 0, waterUploads: 0, lastFrameMs: 0,
    pending: false, quarantined: false, issues: [] };
  function emit(event: ShaderPackEngineEvent): void {
    // Host observers cannot turn a committed transaction into a rollback.
    for (const listener of listeners) { try { listener(event); } catch { /* host observer */ } }
  }
  function cleanState(): void {
    gl.bindVertexArray(null); gl.bindBuffer(gl.ARRAY_BUFFER, null); gl.bindFramebuffer(gl.FRAMEBUFFER, null);
    gl.bindRenderbuffer(gl.RENDERBUFFER, null); gl.depthMask(true); gl.colorMask(true, true, true, true);
    gl.blendEquation(gl.FUNC_ADD); gl.disable(gl.BLEND); gl.disable(gl.CULL_FACE);
    gl.disable(gl.DEPTH_TEST); gl.disable(gl.SCISSOR_TEST); gl.activeTexture(gl.TEXTURE0);
  }
  function updateStats(): void {
    stats.id = active?.source.id ?? null; stats.layer = active?.source.layer ?? null; stats.rev = active?.source.rev ?? null;
    stats.quality = quality; stats.scale = active?.resources.targets.plan.scale ?? null;
    stats.bytes = active?.resources.targets.bytes ?? 0; stats.pending = !!pending; stats.quarantined = quarantined;
  }
  function report(source: ShaderPackSource, issues: ShaderPackIssue[]): ShaderPackLoadOutcome {
    stats.issues = issues;
    emit({ type: "error", id: source.id, layer: source.layer, rev: source.rev, issues });
    return { ok: false, id: source.id, layer: source.layer, rev: source.rev, issues };
  }
  function abortPending(): void {
    if (!pending) return;
    const old = pending; pending = null;
    if (!lost) old.load.transaction.abort();
    old.resolve({ ok: false, superseded: true }); updateStats();
  }
  function passIssues(revision: Revision): ShaderPackIssue[] {
    return revision.source.manifest.passes.flatMap(spec => {
      const message = passInputOverflow(gl, spec);
      return message ? [{ code: "budget" as const, pass: spec.id, message }] : [];
    });
  }
  function executors(revision: Revision): PassExecutor[] {
    return revision.source.manifest.passes.map(spec => {
      const p = revision.programs.get(spec.id);
      return createPassExecutor(gl, spec, revision.bank, { program: p?.handle ?? undefined,
        frag: p?.frag, vert: p?.vert, layout: revision.layout,
        mesh: revision.resources.meshes.get(spec.id) ?? revision.resources.quad });
    });
  }
  function buildRevision(load: PreparedLoad, resources: EngineResources): Revision {
    const manifest = load.source.manifest, bank = new SignalBank(manifest), camera = new PackCamera(options.slot, manifest.camera);
    const sameId = active?.source.id === load.source.id ? active : null;
    if (sameId) { bank.restore(sameId.bank.snapshot()); camera.restore(sameId.camera.snapshot()); }
    resources.sim?.publish(bank);
    if (heldPose) camera.setSourceOverride(heldPose.elevation);
    const data: ShaderPackFrameData = { time: 0, dt: 0, frame: stats.frames, timeOfDay: 0, season: 0,
      environment: null, lighting, projection: [0, 0, 0, 0], width, height, dpr: 1, quality: QUALITY_VALUE[quality],
      camera: camera.uniforms, params: Object.fromEntries(Object.entries(manifest.params ?? {}).map(([n, p]) => [n, p.default])),
      simUniforms: resources.sim?.uniforms ?? {}, sky: null };
    const skyPass = manifest.passes.find(p => p.type === "ws-sky");
    const precip = manifest.passes.some(p => p.type === "ws-precip");
    const skySpec: ShaderPackSkySpec | null = skyPass || precip
      ? { sky: skyPass ? { profile: skyPass.profile, layers: skyPass.layers } : null, precip } : null;
    if (sameId && JSON.stringify(sameId.skySpec) === JSON.stringify(skySpec)) data.sky = sameId.context.data.sky;
    const context: PassExecutionContext = { frame: null!, data, targets: resources.targets,
      textures: resources.textures, sim: resources.sim, sky, now, view: null };
    const revision: Revision = { source: load.source, programs: load.programs, layout: load.layout,
      resources, bank, camera, cadence: new PackCadence(bank, manifest.cadence), passes: [],
      simIndex: manifest.passes.findIndex(p => p.type === "sim"),
      requestedWidth: width, requestedHeight: height,
      reads: [],
      gates: new Uint8Array(manifest.passes.length), mipmaps: [], context, skySpec };
    context.view = { frame: null!, camera: camera.uniforms, environment: null! };
    revision.passes = executors(revision);
    for (const [name, target] of Object.entries(manifest.targets ?? {})) {
      revision.mipmaps.push({ name, expression: typeof target.mipmap === "string" ? bank.compile(target.mipmap) : !!target.mipmap, dirty: false });
    }
    revision.reads = revision.passes.map(p => {
      const refs = "inputs" in p.spec ? Object.values(p.spec.inputs ?? {}) : [];
      return revision.mipmaps.flatMap((mip, i) => refs.some(ref => ref === "target:" + mip.name || ref === "target:" + mip.name + ":prev") ? [i] : []);
    });
    if (sameId) transferLifecycles(sameId, revision);
    return revision;
  }
  function transferLifecycles(old: Revision, next: Revision): void {
    const changedTargets = new Set<string>();
    if (old.resources.targets !== next.resources.targets) for (const name of next.resources.targets.targets.keys()) changedTargets.add(name);
    const paramsChanged = JSON.stringify(old.source.manifest.params) !== JSON.stringify(next.source.manifest.params);
    const derivationChanged = JSON.stringify(old.source.manifest.camera) !== JSON.stringify(next.source.manifest.camera)
      || JSON.stringify(old.source.manifest.signals) !== JSON.stringify(next.source.manifest.signals);
    for (const pass of next.passes) {
      const prev = old.passes.find(p => p.spec.id === pass.spec.id);
      let changed = !prev || paramsChanged || derivationChanged || JSON.stringify(prev.spec) !== JSON.stringify(pass.spec)
        || old.programs.get(pass.spec.id)?.signature !== next.programs.get(pass.spec.id)?.signature;
      if (pass.spec.type === "mesh") {
        for (const file of [pass.spec.geometry, pass.spec.instanceData]) {
          if (file && old.source.text[file] !== next.source.text[file]) changed = true;
        }
      }
      if ("inputs" in pass.spec) for (const ref of Object.values(pass.spec.inputs ?? {})) {
        const [kind, name] = ref.split(":");
        if (kind === "target" && changedTargets.has(name!)) changed = true;
        if (kind === "sim" && old.resources.sim !== next.resources.sim) changed = true;
        if (kind === "texture") {
          const a = old.source.manifest.textures?.[name!], b = next.source.manifest.textures?.[name!];
          if (JSON.stringify(a) !== JSON.stringify(b) || a && b && old.source.images[a.file] !== next.source.images[b.file]) changed = true;
        }
      }
      if (!changed && prev) {
        pass.lifecycle.restore(prev.lifecycle.snapshot());
        if (old.resources.targets === next.resources.targets) pass.restoreState(prev.snapshotState());
      }
      else { const target = targetOf(pass); if (target) changedTargets.add(target); }
    }
  }
  function pollPending(): void {
    const p = pending;
    if (!p) return;
    const status = p.load.transaction.poll();
    if (status === "pending") return;
    if (typeof status === "object") {
      pending = null;
      p.resolve(report(p.load.source, [{ code: status.code ?? "compile", ...status.error }]));
      updateStats(); return;
    }
    let resources: EngineResources | null = null;
    const samplerMarker = skySamplerCacheMarker(gl);
    try {
      // A load can span a resize/quality change; replan before allocating.
      p.load.plan = makePlan(gl, p.load.source, quality, width, height);
      if (p.load.plan.refused) throw new EngineLoadError([{ code: "budget", message: p.load.plan.refused }]);
      resources = allocateResources(gl, p.load.source, p.load.plan, quality,
        !p.rebuild && active?.source.id === p.load.source.id ? active.resources : null);
      const compiled = p.load.transaction.commit();
      for (const [key, program] of compiled) p.load.programs.get(key)!.handle = program;
      const next = buildRevision(p.load, resources), previous = active;
      if (p.rebuild) {
        for (const pass of next.passes) pass.reset();
        if (resources.sim && previous?.resources.sim?.id === resources.sim.id) resources.sim.restore(previous.resources.sim.snapshot());
      }
      // Carried sim resizing is delayed until the candidate is ready to commit.
      resources.sim?.ensure(resources.targets.plan.simWidth, resources.targets.plan.simHeight);
      sky?.select(next.skySpec);
      active = next; pending = null; stats.issues = passIssues(next);
      if (stats.issues.length) emit({ type: "error", id: next.source.id, layer: next.source.layer, rev: next.source.rev, issues: [...stats.issues] });
      watchdog.bind(`${next.source.id}\0${next.source.layer}\0${next.source.rev}`);
      governor.reset();
      applyPose(next);
      if (!previous || previous.source.id !== next.source.id) lastTime = null;
      if (previous) { deletePrograms(gl, previous.programs, next.programs); disposeResources(gl, previous.resources, next.resources); }
      cleanState(); updateStats();
      p.resolve({ ok: true, id: next.source.id, layer: next.source.layer, rev: next.source.rev });
      emit({ type: "committed", id: next.source.id, layer: next.source.layer, rev: next.source.rev });
    } catch (error) {
      p.load.transaction.abort();
      deletePrograms(gl, p.load.programs, active?.programs);
      if (resources) disposeResources(gl, resources, active?.resources);
      releaseSkySamplerTexturesSince(gl, samplerMarker);
      if (active) {
        const plan = active.resources.targets.plan;
        active.resources.sim?.ensure(plan.simWidth, plan.simHeight);
        sky?.select(active.skySpec);
      }
      pending = null;
      const issues = error instanceof EngineLoadError ? error.issues : [{ code: "texture" as const, message: String(error) }];
      p.resolve(report(p.load.source, issues)); updateStats();
    }
  }
  function replan(r: Revision, nextWidth: number, nextHeight: number): TargetPlan {
    const plan = makePlan(gl, r.source, quality, nextWidth, nextHeight, true);
    r.requestedWidth = nextWidth; r.requestedHeight = nextHeight;
    const previous = r.resources.targets.plan;
    r.resources.targets.reconfigure(plan);
    if (!plan.overBudget) {
      const applied = r.resources.targets.plan;
      r.resources.sim?.ensure(applied.simWidth, applied.simHeight);
      if (previous.width !== applied.width || previous.height !== applied.height || previous.scale !== applied.scale) {
        for (const pass of r.passes) {
          const name = targetOf(pass), spec = name ? r.source.manifest.targets?.[name] : null;
          if (spec && !Array.isArray(spec.size)) pass.reset();
        }
      }
    }
    updateStats(); return plan;
  }
  function applyPose(r: Revision): void {
    if (!heldPose) return;
    r.camera.setSourceOverride(heldPose.elevation);
    const dt = cameraFrame.dtSeconds; cameraFrame.dtSeconds = 0; r.camera.update(cameraFrame); cameraFrame.dtSeconds = dt;
    r.resources.sim?.pose({ camY: r.camera.uniforms.uAltitude, emergeAge: heldPose.emergeAge, plungeAge: heldPose.plungeAge });
  }
  const engine: ShaderPackEngine = {
    setShaderPack(source) {
      abortPending();
      if (source === null) {
        watchdog.bind(null); governor.reset();
        const previous = active; active = null; heldPose = null; lastTime = null;
        if (previous && !lost) { deletePrograms(gl, previous.programs); disposeResources(gl, previous.resources); }
        sky?.select(null); updateStats();
        return Promise.resolve({ ok: true, id: previous?.source.id ?? "", layer: previous?.source.layer ?? "official", rev: previous?.source.rev ?? "" });
      }
      if (disposed || lost) return Promise.resolve(report(source, [{ code: "context", message: "Shader pack context is unavailable" }]));
      return new Promise(resolve => {
        try {
          const load = prepareLoad(gl, source, quality, width, height, active?.programs ?? null, true, options.slot);
          pending = { load, resolve }; updateStats(); pollPending();
        } catch (error) {
          resolve(report(source, error instanceof EngineLoadError ? error.issues : [{ code: "validation", message: String(error) }]));
        }
      });
    },
    render(frame) {
      if (lost || quarantined || disposed) return false;
      const start = now(); width = frame.width; height = frame.height;
      pollPending();
      const r = active;
      if (!r) return false;
      if (r.requestedWidth !== width || r.requestedHeight !== height) governor.plan(replan(r, width, height), start);
      const budget = 1000 / (r.cadence.evaluate()?.fps ?? 30);
      watchdog.begin(budget);
      if (quarantined) return false;
      try {
        const time = heldPose ? heldTime : frame.time;
        const dt = lastTime === null ? 0 : Math.min(.2, Math.max(0, time - lastTime)); lastTime = time;
        const data = r.context.data;
        data.time = time; data.dt = dt; data.frame = stats.frames; data.timeOfDay = frame.timeOfDay; data.season = frame.season;
        data.width = width; data.height = height; data.dpr = frame.dpr; data.quality = QUALITY_VALUE[quality];
        data.projection = frame.projection; data.environment = r.skySpec ? sky?.update(time) ?? null : null;
        if (data.environment) { updateLighting(lighting, data.environment); data.lighting = lighting; }
        else data.lighting = frame.fallbackLighting;
        Object.assign(cameraFrame, frame.camera);
        cameraFrame.pointerX = frame.camera.pointerX; cameraFrame.pointerY = frame.camera.pointerY;
        cameraFrame.pointerActive = frame.camera.pointerActive; cameraFrame.dragging = frame.camera.dragging;
        cameraFrame.reducedMotion = frame.camera.reducedMotion; cameraFrame.win = frame.camera.win;
        cameraFrame.dtSeconds = dt; cameraFrame.timeSeconds = time; cameraFrame.width = width; cameraFrame.height = height;
        r.camera.update(cameraFrame);
        publishFrame(r.bank, data, frame, r.skySpec ? sky : null);
        stats.passesRun = stats.drawCalls = stats.simPasses = stats.waterUploads = 0;
        const sim = r.resources.sim;
        const simIndex = r.simIndex;
        if (sim && simIndex >= 0) {
          // Sim gates observe the previous frame's declared/sim signals. Publish
          // before bank.step so every drawing gate sees the CURRENT sim result.
          const simPass = r.passes[simIndex]!;
          r.gates[simIndex] = Number(simPass.lifecycle.shouldRun(start));
          if (r.gates[simIndex]) {
            simInput.camY = data.camera.uAltitude; simInput.dtSeconds = dt; simInput.timeSeconds = time;
            simInput.width = r.resources.targets.plan.simWidth; simInput.height = r.resources.targets.plan.simHeight; simInput.hold = !!heldPose;
            sim.step(simInput); simPass.lifecycle.markRan(start);
            stats.simPasses = sim.frameCounters?.drawCalls ?? 0;
            stats.waterUploads = sim.frameCounters?.waterUploads ?? 0; stats.drawCalls = stats.simPasses;
          }
          sim.publish(r.bank);
        }
        r.bank.step(dt);
        for (const mip of r.mipmaps) mip.dirty = false;
        for (let i = 0; i < r.passes.length; i++) {
          const pass = r.passes[i]!;
          if (pass.spec.type !== "sim") r.gates[i] = Number(pass.lifecycle.shouldRun(start));
        }
        r.context.frame = frame;
        r.context.view!.frame = frame; r.context.view!.environment = data.environment!;
        // A null environment means sky drawing is not ready; bind-only sky still
        // executes to make its samplers available to subsequent pack programs.
        const view = r.context.view; if (!data.environment) r.context.view = null;
        let touched = stats.simPasses > 0;
        try {
          for (let i = 0; i < r.passes.length; i++) {
            const pass = r.passes[i]!;
            if (!r.gates[i]) continue;
            if (pass.spec.type === "sim") { stats.passesRun++; continue; }
            // Flush a completed producer before its next sampler consumer. At
            // frame end flush anything still dirty, including when the final
            // gated writer (e.g. precipitation) actually issues no draw.
            for (const index of r.reads[i]!) {
              const mip = r.mipmaps[index]!;
              if (mip.dirty) {
                promotedMipmap(r.resources.targets.targets.get(mip.name)!); mip.dirty = false;
              }
            }
            for (const mip of r.mipmaps) if (mip.name === targetOf(pass)) {
              const enabled = typeof mip.expression === "boolean" ? mip.expression : r.bank.evaluate(mip.expression) !== 0;
              r.resources.targets.targets.get(mip.name)!.setMipmap(enabled);
            }
            touched ||= "frag" in pass.spec || pass.spec.type === "ws-sky" && !!pass.spec.draw && !!sky && !!r.context.view
              || pass.spec.type === "ws-precip" && !!sky && !!r.context.view;
            const result = pass.execute(r.context); stats.passesRun++; stats.drawCalls += result.drawCalls;
            touched ||= result.drawCalls > 0;
            if (result.complete) pass.lifecycle.markRan(start);
            if (result.complete && result.drawCalls) for (const mip of r.mipmaps) if (mip.name === targetOf(pass)) mip.dirty = true;
          }
          for (const mip of r.mipmaps) if (mip.dirty) promotedMipmap(r.resources.targets.targets.get(mip.name)!);
        } finally {
          if (touched) cleanState();
          r.context.view = view; r.context.frame = null!; view!.frame = null!;
        }
        stats.frames++;
        return true;
      } finally {
        frameExtra = options.frameCostHook?.() ?? 0;
        frameBudget = budget;
        stats.lastFrameMs = Math.max(0, now() - start + frameExtra);
        for (const observer of frameObservers) observer(stats.lastFrameMs);
      }
    },
    cadence() {
      if (pending) { pendingCadence.fps = pending.load.source.manifest.cadence?.activeFps ?? 30; return pendingCadence; }
      return active?.cadence.evaluate() ?? null;
    },
    pose(pose) {
      heldPose = { ...pose }; heldTime = pose.time ?? lastTime ?? 0;
      if (active) applyPose(active);
    },
    releasePose() { heldPose = null; active?.camera.setSourceOverride(null); lastTime = null; },
    onContextLost() {
      if (lost || disposed) return;
      lost = true; contextLosses++;
      skyNeedsRestore = true;
      watchdog.contextLost(); governor.reset();
      if (pending) { const p = pending; pending = null; p.resolve(report(p.load.source, [{ code: "context", message: "Context lost while loading pack" }])); }
      active?.resources.sim?.onContextLost(); sky?.onContextLost?.(); updateStats();
      forgetSkySamplerTextures(gl);
      if (active) {
        for (const program of active.programs.values()) program.handle = null;
        active.resources.targets.onContextLost(); active.resources.quad.onContextLost();
        for (const mesh of active.resources.meshes.values()) mesh.onContextLost();
        active.resources.textures.clear(); active.context.data.sky = null;
      }
    },
    onContextRestored() {
      if (!lost || disposed) return;
      const r = active;
      lost = false;
      watchdog.contextRestored();
      if (quarantined) return;
      if (!r) { sky?.onContextRestored?.(); skyNeedsRestore = false; return; }
      try {
        const tx = compileRevision(gl, [...r.programs.values()].map(p => ({ key: p.key, vert: p.vert, frag: p.frag })), { parallel: null });
        const status = tx.poll();
        if (status !== "ready") { tx.abort(); throw new EngineLoadError([{ code: typeof status === "object" ? status.code ?? "compile" : "compile", ...(typeof status === "object" ? status.error : { message: "Context restore compilation pending" }) }]); }
        const handles = tx.commit();
        for (const [key, handle] of handles) r.programs.get(key)!.handle = handle;
        r.resources.targets.rebuild(gl); r.resources.quad.rebuild(gl);
        for (const mesh of r.resources.meshes.values()) mesh.rebuild(gl);
        r.resources.textures.clear(); uploadPackTextures(gl, r.source, r.resources.textures);
        r.resources.sim?.onContextRestored(gl); sky?.onContextRestored?.(); skyNeedsRestore = false;
        r.passes = executors(r); applyPose(r); lastTime = null; stats.issues = passIssues(r); cleanState(); updateStats();
      } catch (error) {
        quarantined = true;
        deletePrograms(gl, r.programs);
        for (const p of r.programs.values()) p.handle = null;
        r.resources.targets.dispose(); r.resources.quad.dispose();
        for (const mesh of r.resources.meshes.values()) mesh.dispose();
        for (const texture of r.resources.textures.values()) gl.deleteTexture(texture);
        r.resources.textures.clear();
        report(r.source, error instanceof EngineLoadError ? error.issues : [{ code: "context", message: String(error) }]); updateStats();
      }
    },
    stats() { updateStats(); return stats; },
    subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener); }; },
    clearQuarantine() {
      quarantined = false;
      contextLosses = 0; watchdog.reset(); governor.reset();
      if (active && !lost) {
        if (skyNeedsRestore) { sky?.onContextRestored?.(); skyNeedsRestore = false; }
        abortPending();
        try {
          const load = prepareLoad(gl, active.source, quality, width, height, null, false);
          pending = { load, resolve: () => {}, rebuild: true }; pollPending();
          if (stats.issues.some(issue => issue.code !== "budget" || !issue.pass)) quarantined = true;
        } catch (error) {
          quarantined = true;
          report(active.source, error instanceof EngineLoadError ? error.issues : [{ code: "context", message: String(error) }]);
        }
      }
      updateStats();
    },
    dispose() {
      if (disposed) return;
      abortPending();
      watchdog.dispose();
      if (active && !lost) { deletePrograms(gl, active.programs); disposeResources(gl, active.resources); }
      if (!lost) disposeSkySamplerTextures(gl);
      active = null; disposed = true; sky?.select(null); listeners.clear(); frameObservers.clear(); updateStats();
    },
  };
  const hooks: ShaderPackEngineInternals = {
    setQuality(level) {
      if (quality === level || lost || disposed) return active?.resources.targets.plan ?? null;
      quality = level;
      const plan = active ? replan(active, width, height) : null;
      if (active) {
        for (const mesh of active.resources.meshes.values()) mesh.setQuality(level);
        active.bank.set("quality", QUALITY_VALUE[level]); active.context.data.quality = QUALITY_VALUE[level];
      }
      emit({ type: "quality", level }); updateStats();
      if (plan) governor.plan(plan, now());
      return plan;
    },
    quarantine(reason) {
      if (quarantined) return;
      watchdog.quarantine();
      quarantined = true; updateStats();
      if (active) emit({ type: "quarantine", id: active.source.id, layer: active.source.layer, rev: active.source.rev, reason });
    },
    get contextLosses() { return contextLosses; },
    observeFrames(listener) { frameObservers.add(listener); return () => { frameObservers.delete(listener); }; },
  };
  internals.set(engine, hooks);
  let frameExtra = 0, frameBudget = 1000 / 30;
  const governor = createQualityGovernor({ quality: () => quality, setQuality: hooks.setQuality,
    fits(level) {
      if (!active) return false;
      const plan = active.resources.targets.plan;
      return !planTargets(active.source.manifest, { ...plan.options, width, height, quality: level, running: true }).overBudget;
    } });
  const watchdog = createFrameWatchdog(gl, now, { quarantine: hooks.quarantine,
    measured: (milliseconds, budget) => governor.observe(milliseconds, budget, now()) });
  hooks.observeFrames(milliseconds => watchdog.end(milliseconds, frameExtra, frameBudget));
  return engine;
}
