import type {} from "../../ws-overlay-broker.ts";
import { mountStudioLayout } from "./layout.ts";
import { mountStudioWave2 } from "./wave2.ts";
import type { StudioAsset } from "./asset.ts";
import { createStudioAuthoringController } from "./authoring-controller.ts";
import { createWorkspaceLimbs } from "./workspace-limbs.ts";
import { mountLimbPanel } from "./limb-panel.ts";
import { renderAuthoringTimeline } from "./authoring-timeline.ts";
import { mountStudioInspectorPanel } from "./inspector-panel.ts";
import { mountStudioToolbar } from "./toolbar.ts";
import { createStudioHostActions } from "./host-actions.ts";
import { mountStudioAgentView, mountStudioChatPane } from "./agent-view.ts";
import { recompileStudioAsset } from "./asset.ts";
import { createStudioEchoGuard } from "./sync.ts";
import type { StudioSaveScope } from "./save.ts";
import { createStudioSaveQueue } from "./save.ts";
import { collectWrappedOffsetTweaks, extractNumericLiterals, formatASTPath } from "./numbers.ts";
import { groupTimeline, selectTimelineGroup } from "./timeline.ts";
import { bindGizmo, createGizmoDrag } from "./gizmo.ts";
import { createCuePreviewState } from "./cue-preview-time.ts";
import type { GizmoDrag, GizmoEdit } from "./gizmo.ts";
import { createSelectionController } from "./selection-controller.ts";
import { createSelectionSync } from "./selection-sync.ts";
import { createWorkspaceContext } from "./context.ts";
import { mountStudioContextChip } from "./studio-context-chip.ts";
import { createWorkspaceCaptureEvaluator } from "./workspace-capture.ts";
import { mountStudioCapture } from "./capture-controller.ts";
import type { StudioTweak } from "./context.ts";
import { applyStudioPreview } from "./preview.ts";
import { mountViewportShortcuts } from "./viewport-shortcuts.ts";
import { mountTimelineRange } from "./timeline-range-controller.ts";
import { openStudioEvents } from "./studio-events.ts";
import { createStudioLoopMemory } from "./loop-memory.ts";
import { renderStudioInspector, studioButton, studioNode, studioText } from "./inspector.ts";
import type { DrawerMode, StudioBridge, StudioItem, StudioClipAPI, StudioSelectOptions, StudioWorkspace } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { browserSimDeps, mountStudioSimulator } from "./sm-panel.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { createStageFrameScheduler, createStudioMixerDriver } from "./sm-stage-driver.ts";
import { studioClipMarks } from "./sm-clip-mark-controls.ts";
import { createStudioSpawnPreview } from "./sm-spawn-preview.ts";
import { createIntentPlayer } from "./sm-stage-player.ts";
import { createSentinelSeeder } from "./sentinel-seeding.ts";
import { mountStudioDeck } from "./deck.ts";
import { mountCalibrationStrip } from "./calibration-strip.ts";
import { mountPackModals } from "./pack-modals.ts";
import { mountStudioDrawer } from "./drawer.ts";
import { convertV1Clip, createNewV2Clip, jsonRequest, reconcilePackManifest, reloadStudioParents, resolveInitialTab } from "./pack-sync.ts";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);
const etag = (value: string) => value.replace(/^"|"$/g, "");

export function mountStudioWorkspace(S: StudioBridge, api: StudioClipAPI): StudioWorkspace {
  const { state, history } = S;
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;
  const closedPanel = byId("studioAgentClosed");
  const restartButton = byId<HTMLButtonElement>("studioAgentRestart");
  const library = byId("studioLibrary");

  const inspectorPanel = mountStudioInspectorPanel(S);
  const tweaks: StudioTweak[] = [];
  const baselines = new Map<string, ClipV2Document>();
  const loops = createStudioLoopMemory();
  const errors = new Map<string, string>();
  const echoes = createStudioEchoGuard();

  const spawnPreview = createStudioSpawnPreview(S);
  const mixerDriver = createStudioMixerDriver({
    ...spawnPreview,
    has: name => state.items.get(name)?.kind === "clip-v2" || !!state.boot.stdRefs?.includes(name),
    programOf: key => state.items.get(key)?.v2Asset?.program ?? null,
    async loadAsset(key) {
      if (!state.packInfo) return null;
      try { return await api.open({ id: state.packInfo.id, rev: state.rev, manifest: state.manifest }, key); }
      catch { return null; }
    },
    engine() {
      for (const item of state.items.values()) if (item.v2Asset?.engine) return item.v2Asset.engine;
      return null;
    },
    busy: () => gesture,
    applyPreview: (asset, elapsed, dt) => { S.stage?.applyClipV2?.(asset as unknown as StudioAsset, elapsed, dt); },
    suspendStageTransport(on) {
      const kind = current()?.kind === "vrma" ? "vrma" : "clip";
      if (on) S.stage?.setPlaying?.(false, kind);
      else if (state.playing) S.stage?.setPlaying?.(true, kind);
    },
    restorePreview() { S.evaluateCurrentPose(); },
    onMark: (name, clipKey, timeSec, frameToken) => { simulator.session.clipMark(name, clipKey, timeSec, frameToken); },
    onDiagnostic: message => { simulator.session.mixerDiagnostic(message); },
  }, (ms, fn) => { const timer = window.setTimeout(fn, ms); return () => window.clearTimeout(timer); },
  createStageFrameScheduler(() => S.stage));
  const player = createIntentPlayer({ ...mixerDriver.deps, onIntent: spawnPreview.onIntent, onStep: spawnPreview.onStep });
  const cref: { current?: ReturnType<typeof mountStudioCapture> } = {};
  const simulator = mountStudioSimulator({ ...browserSimDeps(), ...spawnPreview, player, mixer: mixerDriver,
    layeredCapture: () => void cref.current?.layered(), layeredBusy: () => !!cref.current?.busy() }, studioClipMarks(S, api));

  let events: EventSource | undefined, packGeneration = 0, saveTimer = 0, contextTimer = 0;
  const selectionController = createSelectionController();
  let dragDraft: ClipV2Document | null = null;
  let displayedGroup = "", gesture = false, drag: GizmoDrag | undefined, lastEdit: GizmoEdit | undefined;
  let gestureItem: StudioItem | undefined, gestureBase: ClipV2Document | undefined, dragItem: StudioItem | undefined;
  let gestureStep: readonly unknown[] | undefined, gestureAtS = 0;
  let eventWork: Promise<void> = Promise.resolve();
  let initialTabApplied = false;
  const cuePreview = createCuePreviewState();
  const gestureWaiters: (() => void)[] = [];

  const editable = () => S.isPackAuthorable(state.packInfo).ok;
  const packURL = () => "/api/companion/packs/" + encodeURIComponent(state.packInfo!.id);
  const current = () => S.getSelectedItem();
  const getPreviewTime = (item: StudioItem, total: number): number => {
    if (item !== current() || item.kind !== "clip-v2") return total;
    const sel = selectionController.get();
    return cuePreview.time(live(item), sel.kind === "cue" ? sel.stepIndex : -1, state.playTime, total, !!state.playing, gesture);
  };
  const selectionSync = createSelectionSync(S, selectionController, {
    document: () => { const item = current(); return item?.kind === "clip-v2" ? live(item) : null; },
    readOnly: () => current()?.kind !== "clip-v2" || !!current()?.readOnly,
    repose: () => { if (selectionController.get().kind === "cue") cuePreview.activate(-1); S.evaluateCurrentPose(); pose(); },
  });
  const showError = (error: unknown) => S.showBanner(message(error), {
    error: true, reload: !!(error && typeof error === "object" && "reload" in error && error.reload),
  });
  let studioReplyId = "", sessionGeneration = 0;
  const { agentControls, frame, interruptHold, stopButton, closeButton } = mountStudioAgentView({
    editable, canHydrate: () => state.boot.agents !== false,
    closed: () => { studioReplyId = ""; }, showError,
  });
  const assertIdle = () => { if (gesture) throw new Error("Finish the active Studio edit before sending"); };
  const flushQueue = createStudioSaveQueue(scope => { assertIdle(); return S.saveDirtyBatch(scope); }, scope =>
    [...state.items.values()].some(item => item.dirty && !item.readOnly && !item.stdRef && (scope === "all" || item.kind === "clip-v2")) || (scope === "all" && state.calibrationDirty));

  const modals = mountPackModals(S, showError);
  const calibrationStrip = mountCalibrationStrip(S);
  const deck = mountStudioDeck(S, {
    selectClip: key => S.selectClip(key, { focusTimeline: true }),
    convertV1: key => convertV1(key),
    createNewV2: key => createNewV2(key),
    openVrmModal: file => modals.openVrmModal(file),
    onError: showError,
  });
  const drawerUi = mountStudioDrawer(S, {
    editable,
    current,
    getSimStatus: () => simulator.getStatus(),
    setDrawerMode: mode => setDrawerMode(mode),
    updateMetadata: (desc, expose) => updateItemMetadata(desc, expose),
    applySource: raw => source(raw),
    convertV1: key => convertV1(key),
    toggleRows() {
      S.ui.inspBody.classList.toggle("rsa-rows");
      displayedGroup = "";
      inspector();
    },
    onError: showError,
  });
  simulator.onStatusChange(() => { deck.render(); drawerUi.sync(); wave2.sync(); });

  function setDrawerMode(nextMode: DrawerMode): void {
    const prev = state.drawerMode;
    drawerUi.closePopovers();
    if (prev === "sm" && nextMode !== "sm") { simulator.setActive(false); simulator.stop(); }
    state.drawerMode = nextMode;
    if (prev === "calibration" && nextMode !== "calibration") selectionController.clear(false);
    inspectorPanel.sync();
    if (nextMode === "calibration") {
      pose();
      const target = state.calibrationTarget || "laptop";
      state.calibrationTarget = target;
      S.stage?.setCalibrationProp?.(target);
      calibrationStrip.sync();
      if (target !== "ci_badge") {
        if (state.propId === "none") S.setPropMode?.(target === "smartphone" ? "smartphone" : "laptop");
        S.syncStageMode?.();
      } else {
        S.syncStageMode?.();
      }
    } else if (nextMode === "sm") {
      S.stage?.setAuthorGizmo?.(null);
      S.stage?.setCalibrationProp?.("none");
      S.syncStageMode?.();
      simulator.setActive(true);
    } else if (prev === "calibration" || prev === "sm") {
      S.stage?.setCalibrationProp?.("");
      S.syncStageMode?.();
      pose();
    }
    drawerUi.sync();
    if (nextMode === "timeline-v2") { displayedGroup = ""; inspector(); S.renderTimeline(); }
    else if (nextMode === "timeline-v1") { S.renderTimeline(); }
    deck.render();
  }

  async function flush(scope: StudioSaveScope = "all") {
    clearTimeout(saveTimer);
    assertIdle();
    history.flushPendingTx();
    try { await eventWork; assertIdle(); await flushQueue(scope); assertIdle(); } catch (error) { showError(error); throw error; }
  }
  function release() {
    clearTimeout(saveTimer);
    saveTimer = window.setTimeout(() => { void flush("v2").catch(showError); }, 300);
    time();
  }
  function refresh() {
    displayedGroup = "";
    S.renderRail(); S.renderTimeline(); S.renderInspector(); S.renderExpoStrip(); S.syncTopBar(); S.evaluateCurrentPose();
    drawerUi.sync();
  }
  function install(item: StudioItem, document: ClipV2Document) {
    if (!item.v2Asset) throw new Error("Clip compile context missing");
    item.v2Asset = recompileStudioAsset(item.v2Asset, document);
    item.clip = item.v2Asset.document;
    item.diskInvalid = false;
    mixerDriver.invalidatePack(item.key);
    history.syncItemDirty(item);
    S.evaluateCurrentPose(); S.syncTopBar();
  }
  const authoring = createStudioAuthoringController(S, {
    install, refresh, release, seek, changed: time,
    rebindCue: selectionSync.rebindCue, gizmoView: selectionSync.view,
    selected: () => { const s = selectionController.get(); return s.kind === "cue" && s.cueKey ? { cueKey: s.cueKey, stepIndex: s.stepIndex, slot: s.slot } : null; },
    editTarget: () => selectionController.get().editTarget,
  });
  const limbs = createWorkspaceLimbs(S, authoring, { begin, end,
    activeCue: () => selectionController.get().kind === "cue" ? selectionController.get().cueKey : null });
  const limbPanel = mountLimbPanel(S, limbs);
  // Mount before viewport keys so Escape clears a set range.
  const timelineRange = mountTimelineRange(S, { range: request => captures.range(request) });
  mountViewportShortcuts(S, selectionController, { seek, previous: authoring.actions.previous, next: authoring.actions.next, pose });
  const live = (item: StudioItem) => authoring.getDocument() ?? item.clip;
  const reporter = createWorkspaceContext(S, authoring, { selectedStep: () => selectionController.get().stepIndex, tweaks, errors,
    bound: () => !!state.packInfo && editable() && boundPack === state.packInfo.id });
  const chip = mountStudioContextChip(() => reporter.snapshot());
  const captures = mountStudioCapture(S, { replyId: () => studioReplyId,
    prepare: async () => { assertIdle(); await eventWork; await context(); },
    evaluator: () => createWorkspaceCaptureEvaluator(S, { refresh, pose }), captured: chip.captured, error: showError,
    layered: { session: simulator.session, mixerDriver } });
  cref.current = captures;
  mountStudioToolbar(S, { selection: selectionController,
    transform(mode, space) { if (selectionController.get().kind === "bone") authoring.transform(mode, space); pose(); },
    pose: authoring.poseAction, key: authoring.key });

  function begin() {
    const item = current(); if (!item || item.readOnly) return;
    simulator.stop();
    clearTimeout(saveTimer); gesture = true;
    gestureItem = item; gestureBase = item.clip ?? undefined;
    const baseDoc = live(item);
    gestureStep = baseDoc?.steps[selectionController.get().stepIndex];
    gestureAtS = (selectionController.get().editTarget === "source" ? selectionController.get().cueKey?.atS : undefined) ?? Math.round(state.playTime * 1000) / 1000;
    history.beginTx({ kind: "item", key: item.key });
    authoring.beginEdit();
  }
  function end(commit = true) {
    if (!gesture) return;
    gesture = false;
    authoring.endEdit(commit);
    if (gestureBase && gestureItem?.clip) {
      const before = new Map(extractNumericLiterals(gestureBase).map(chip => [formatASTPath(chip.path), chip.value]));
      for (const chip of extractNumericLiterals(gestureItem.clip)) {
        const path = formatASTPath(chip.path), previous = before.get(path);
        if (previous !== undefined && previous !== chip.value) tweaks.push({ path, before: previous, after: chip.value, at: new Date().toISOString() });
      }
      tweaks.push(...collectWrappedOffsetTweaks(gestureItem.clip, gestureStep, gestureAtS, new Date().toISOString()));
      if (tweaks.length > 16) tweaks.splice(0, tweaks.length - 16);
    }
    gestureItem = undefined; gestureBase = undefined; gestureStep = undefined; gestureAtS = 0;
    history.commitTx();
    gestureWaiters.splice(0).forEach(resolve => resolve()); S.syncTopBar();
    if (!displayedGroup) inspector();
    S.renderTimeline(); release();
  }

  async function source(raw: string) {
    const item = current(); if (!item?.v2Asset || item.readOnly) return;
    const checked = item.v2Asset.engine.validateClipV2(raw, item.clip!.key);
    authoring.guard(checked.document);
    const asset = item.v2Asset, gen = packGeneration;
    const closure = await asset.engine.loadClipClosure(item.key, async (kind, key) => {
      if (key === item.key && kind === "v2") return raw;
      const url = kind === "std" ? "/api/companion/clips-v2/std/" + key.slice(4).split("/").map(encodeURIComponent).join("/") + ".clip2.json"
        : packURL() + (kind === "v2" ? "/clips-v2/" : "/clips/") + encodeURIComponent(key) + (kind === "v2" ? ".clip2.json" : ".clip.json") + "?rev=" + encodeURIComponent(state.rev);
      const response = await fetch(url, { credentials: "same-origin" });
      if (response.status === 404) return undefined;
      if (!response.ok) throw new Error("Dependency load failed (" + response.status + ")");
      return response.text();
    });
    if (gen !== packGeneration || current() !== item) throw new Error("Selection changed while validating source");
    const program = asset.engine.compileClosure(closure);
    const info = asset.engine.createPlayback(program).info;
    history.runTx({ kind: "item", key: item.key }, () => {
      item.clip = checked.document;
      item.v2Asset = { ...asset, document: checked.document, program, duration: info.duration / 1000, loop: info.loop };
      item.diskInvalid = false; history.syncItemDirty(item);
    });
    loops.observe(item.key, checked.document.loop, checked.document.loop === false);
    drawerUi.closePopovers();
    refresh(); release();
  }

  function updateItemMetadata(description: string, expose: boolean) {
    const item = current(); if (!item || item.readOnly) return;
    history.runTx({ kind: "item", key: item.key }, () => {
      item.description = description; item.expose_to_agent = expose; history.syncItemDirty(item);
    });
    drawerUi.sync(); S.syncTopBar(); deck.render(); release();
  }

  function inspector() {
    wave2.sync();
    inspectorPanel.sync();
    authoring.sync();
    const item = current(), doc = item ? live(item) : null;
    if (!doc || item?.kind !== "clip-v2") return;
    // Mid-drag rebuild detaches captured chip; end() re-renders.
    if (gesture) { displayedGroup = ""; return; }
    const group = selectTimelineGroup(groupTimeline(doc), state.playTime);
    renderStudioInspector(S.ui.inspBody, doc, group, !!item.readOnly,
      baselines.get(item.key) ?? doc, item.description ?? "", !!item.expose_to_agent, {
        begin, end, source, error: showError,
        cue(index, slot = "target") {
          cuePreview.activate(index); selectionSync.selectCue(index, slot); S.evaluateCurrentPose(); pose(); time();
        },
        bone(name, stepIndex) {
          cuePreview.activate(stepIndex ?? -1); selectionSync.selectBone(name); S.evaluateCurrentPose(); pose(); time();
        },
        number(chip, value) {
          if (!item.clip || item.readOnly) return;
          cuePreview.activate(chip.stepIndex); authoring.number(chip, value);
        },
        metadata: updateItemMetadata,
      }, { compact: true, selection: selectionController.get });
    limbPanel.sync();
    displayedGroup = item.key + ":" + group?.atS;
    drawerUi.sync();
  }

  function seek(at: number, previewCue = false) {
    state.playTime = state.v2Total = at; S.setPlaying(false);
    cuePreview.seek(-1, previewCue); selectionSync.rebindPlayhead();
    S.updateTimelineTimeReadout(current()?.v2Asset?.duration ?? 0); S.evaluateCurrentPose(); pose(); inspector();
  }

  function timeline() {
    authoring.sync();
    // A keyframe click seeks without changing panel visibility.
    renderAuthoringTimeline(S, (at, previewCue) => { seek(at, !!previewCue); }, authoring.retime, authoring.getLockedKeyframesSummary());
    wave2.sync();
  }

  function time() {
    authoring.sync();
    limbPanel.sync();
    chip.sync();
    const item = current(), doc = item ? live(item) : null;
    const previousSelection = selectionController.get();
    selectionSync.rebindPlayhead();
    if (!gesture && previousSelection !== selectionController.get()) pose();
    if (doc && item?.kind === "clip-v2") {
      const group = selectTimelineGroup(groupTimeline(doc), state.playTime);
      if (!gesture && displayedGroup !== item.key + ":" + group?.atS) inspector();
    }
    wave2.time();
    if (!contextTimer) contextTimer = window.setTimeout(() => { contextTimer = 0; void context().catch(showError); }, 180);
  }

  function context(previewAck?: string): Promise<void> {
    chip.sync();
    return reporter.post(previewAck);
  }
  const clearContext = reporter.clear;
  let boundPack = "";
  window.addEventListener("pagehide", event => {
    if (event.persisted) interruptHold?.cancel();
    else interruptHold?.destroy();
    if (boundPack) clearContext(boundPack);
    events?.close(); events = undefined;
    agentControls.resetCloseArm();
  });
  window.addEventListener("pageshow", event => {
    if ((event.persisted || !events) && boundPack && editable() && state.packInfo?.id === boundPack) {
      openEvents(boundPack, packGeneration);
      if (studioReplyId) void agentControls.hydrate();
    }
  });
  window.addEventListener("blur", () => agentControls.resetCloseArm());

  function pose() {
    if (state.drawerMode !== "calibration" && gesture) return;
    authoring.sync();
    selectionSync.pose();
    limbPanel.sync();
  }

  function selection() {
    authoring.sync();
    simulator.stop();
    const item = current(); selectionController.reset(); cuePreview.clear();
    drawerUi.resetDeleteArm();
    const unpackBtn = byId("studioUnpack");
    if (unpackBtn) unpackBtn.hidden = !editable() || !item?.stdRef;
    if (item?.kind === "clip-v2" && item.clip && !baselines.has(item.key)) baselines.set(item.key, item.clip);
    if (state.drawerMode !== "calibration" && state.drawerMode !== "sm") {
      state.drawerMode = drawerUi.timelineModeFor(item);
    }
    if (item?.kind !== "clip-v2") drawerUi.setConvertWarnings([]);
    displayedGroup = "";
    drawerUi.sync();
    inspector();
    pose();
    deck.render();
    time();
  }

  function restore() {
    const item = current();
    authoring.clear("restore");
    if (item?.clip && item.v2Asset) {
      try { item.v2Asset = recompileStudioAsset(item.v2Asset, item.clip); } catch (error) { showError(error); }
      if (!item.diskInvalid) errors.delete(item.key);
    }
    refresh();
    if (item?.kind === "clip-v2") release();
  }

  function buildPayload(item: StudioItem) {
    if (!item.clip || item.readOnly) throw new Error("Clip is read-only");
    item.v2Asset?.engine.validateClipV2(JSON.stringify(item.clip), item.key);
    const asset = item.v2Asset;
    if (!asset) throw new Error("Clip compile context missing");
    const entry: Record<string, unknown> = {
      ...item.rawEntry, key: item.key, description: item.description ?? "", expose: !!item.expose_to_agent,
      loop: asset.loop !== null && asset.loop !== false,
    };
    if (asset.duration >= .1) entry.duration_s = asset.duration;
    else delete entry.duration_s;
    echoes.begin(item.key, item.clip);
    return { clip: item.clip, entry };
  }

  async function applyEvent(data: Record<string, unknown>, invalid = false, fetchedAsset?: StudioAsset) {
    const key = String(data.key || "");
    const errorKey = key || String(data.path || "clips-v2/");
    if (!key) {
      if (invalid) { errors.set(errorKey, String(data.error || "Clip validation failed")); showError(errorKey + ": " + errors.get(errorKey)); }
      else if (data.path === "pack.json") await reconcile();
      return;
    }
    const gen = packGeneration, id = state.packInfo!.id;
    if (gesture) await new Promise<void>(resolve => gestureWaiters.push(resolve));
    if (gen !== packGeneration || state.packInfo?.id !== id) return;
    let item = state.items.get(key);
    if (invalid) {
      errors.set(key, String(data.error || "Clip validation failed"));
      if (item) {
        history.beginTx({ kind: "item", key }); item.diskInvalid = true; item.remoteEpoch = (item.remoteEpoch ?? 0) + 1; history.commitTx();
        history.recordSavedItem(item);
      }
      showError(key + ": " + errors.get(key)); return;
    }
    const document = data.clip as ClipV2Document | undefined;
    if (!document) return;
    if (data.source === "put" && await echoes.consume(key, document, String(data.etag || ""))) return;
    if (gen !== packGeneration || state.packInfo?.id !== id) return;
    const asset = fetchedAsset ?? await api.open({ id, rev: state.rev, manifest: state.manifest }, key);
    if (gen !== packGeneration || state.packInfo?.id !== id) return;
    const isSentinel = typeof data.isSentinel === "boolean" ? data.isSentinel : !!item?.isSentinel;
    if (!item) {
      item = {
        key, kind: "clip-v2", clip: null, v2Asset: null, saved: true, isSentinel,
        rawEntry: { key, description: "", expose: false }, description: "", expose_to_agent: false,
      };
    } else if (item.kind !== "clip-v2") {
      // Upgrade builtin sentinel placeholder or converted legacy v1 clip to saved clip-v2.
      Object.assign(item, {
        kind: "clip-v2", saved: true, isSentinel,
        rawEntry: item.rawEntry || { key, description: item.description || "", expose: !!item.expose_to_agent },
      });
    }
    history.beginTx({ kind: "item", key });
    item.isSentinel = isSentinel;
    item.clip = asset.document; item.v2Asset = asset; item.diskInvalid = false; item.remoteEpoch = (item.remoteEpoch ?? 0) + 1;
    state.items.set(key, item); history.commitTx(); history.recordSavedItem(item);
    loops.observe(key, asset.document.loop);
    mixerDriver.invalidatePack(key);
    errors.delete(key);
    authoring.external(key);
    if (!fetchedAsset) await reloadStudioParents(S, api, key,
      () => gen === packGeneration && state.packInfo?.id === id, (k, err) => { if (err) errors.set(k, message(err)); else errors.delete(k); loops.forget(k); authoring.external(k); });
    if (gen !== packGeneration || state.packInfo?.id !== id) return;
    const banner = byId("studioBanner");
    if (errors.size) showError([...errors].map(([k, err]) => k + ": " + err).join("; "));
    else if (banner) banner.hidden = true;
    refresh();
    try { const channel = new BroadcastChannel("ws-companion-packs"); channel.postMessage({ type: "companion-packs-changed", pack: state.packInfo!.id, rev: state.rev }); channel.close(); } catch { /* unavailable embed */ }
  }

  const reconcile = async (initialRevision?: string) => {
    await reconcilePackManifest({
      S, api, packURL, getGeneration: () => packGeneration, initialRevision, applyEvent, refresh,
      onReload: key => loops.forget(key),
      onDelete: key => { loops.forget(key); errors.delete(key); },
    });
    loops.prune(key => state.items.has(key));
  };
  const mutationCtx = () => ({
    S, editable, packURL, getGeneration: () => packGeneration, flush, reconcile, setDrawerMode,
    setConvertWarnings: (w: string[], k?: string) => drawerUi.setConvertWarnings(w, k),
    flashItem: (k: string) => deck.flashItem(k),
  });
  const convertV1 = (key: string) => convertV1Clip(mutationCtx(), key);
  const createNewV2 = (key: string) => createNewV2Clip(mutationCtx(), key);

  function toggleLoop() {
    const item = current();
    if (!item?.clip || item.kind !== "clip-v2" || item.readOnly) return;
    const rawDur = Number(item.clip.dur) || item.v2Asset?.duration || 2;
    const dur = Number.isFinite(rawDur) ? Math.max(0.25, rawDur) : 2;
    const nextDoc: ClipV2Document = { ...item.clip, loop: loops.toggle(item.key, item.clip.loop, dur) };
    history.runTx({ kind: "item", key: item.key }, () => { install(item, nextDoc); });
    S.renderTimeline();
    release();
  }

  async function pack(initialRevision?: string) {
    authoring.clear("pack");
    chip.reset();
    simulator.stop(); mixerDriver.invalidatePack();
    if (boundPack && boundPack !== state.packInfo?.id) clearContext(boundPack);
    boundPack = "";
    const gen = ++packGeneration; events?.close(); events = undefined;
    sessionGeneration++;
    studioReplyId = ""; agentControls.reset();
    if (closedPanel) closedPanel.hidden = true;
    if (restartButton) restartButton.disabled = false;
    gesture = false; gestureItem = undefined; gestureBase = undefined; gestureWaiters.splice(0).forEach(resolve => resolve());
    clearTimeout(saveTimer); clearTimeout(contextTimer); contextTimer = 0; errors.clear(); baselines.clear(); loops.clear(); echoes.clear(); tweaks.length = 0; eventWork = Promise.resolve();
    drawerUi.setConvertWarnings([]);
    for (const item of state.items.values()) item.readOnly = !!item.stdRef || !editable();
    const forkBanner = byId("studioForkBanner");
    if (forkBanner) forkBanner.hidden = editable();
    frame?.removeAttribute("src");
    if (library) {
      library.replaceChildren();
      for (const group of ["motion", "pose", "hand", "fx"]) {
        const details = studioNode("details", "rsa-library-group"); details.open = group === "motion";
        details.append(studioNode("summary", "", "std:" + group));
        for (const ref of state.boot.stdRefs?.filter(r => r.startsWith("std:" + group + "/")) ?? []) {
          details.append(studioButton(ref.slice(ref.indexOf("/") + 1), () => { void previewStd(ref).catch(showError); }, "rsa-library-clip"));
        }
        library.append(details);
      }
    }
    modals.syncPackMenu();
    calibrationStrip.render();
    simulator.pack(state.packInfo ? { id: state.packInfo.id, rev: state.rev, manifest: state.manifest, editable: editable(), liveRev: () => state.rev } : null);

    if (!initialTabApplied) {
      initialTabApplied = true;
      const tab = resolveInitialTab(state.boot.initialTab);
      if (tab === "calibration") state.drawerMode = "calibration";
      else if (tab === "sm") state.drawerMode = "sm";
    }
    layout.restoreTab();
    if (state.drawerMode === "calibration" || state.drawerMode === "sm") setDrawerMode(state.drawerMode);
    else { drawerUi.sync(); deck.render(); }

    if (!editable()) return;
    const id = state.packInfo!.id;
    openEvents(id, gen, initialRevision);
    await startSession(id, gen);
  }

  function openEvents(id: string, gen: number, initialRevision?: string) {
    events?.close();
    const live = () => gen === packGeneration;
    events = openStudioEvents(id, {
      attach: source => captures.listen(source, () => live() && state.packInfo?.id === id),
      live, clip: applyEvent,
      reconcile() {
        const revision = initialRevision;
        initialRevision = undefined;
        return reconcile(revision);
      },
      queue: work => { eventWork = eventWork.then(async () => { if (live()) await work(); }).catch(showError); },
      revision: tag => { state.rev = etag(tag); state.revEpoch = (state.revEpoch ?? 0) + 1; },
      stateMachine(data, failed) {
        if (failed) simulator.error(String(data.error || data.path || "state-machine-error"), state.rev);
        else if (typeof data.etag === "string") simulator.updated(state.rev);
      },
      async preview(command) {
        let applied = false;
        try {
          await applyStudioPreview(command, {
            selectClip: key => S.selectClip(key), selectStd: previewStd, setPlaying: value => S.setPlaying(value), seek,
            async reload() { await reconcile(); refresh(); },
          }, {
            clip: key => state.items.get(key)?.kind === "clip-v2",
            std: ref => !!state.boot.stdRefs?.includes(ref),
            duration: () => current()?.v2Asset?.duration ?? 0,
          });
          applied = true;
        } catch (error) { showError(error); }
        clearTimeout(contextTimer); contextTimer = 0;
        if (live()) await context(applied ? command.id : undefined);
      },
    });
  }

  async function startSession(id: string, gen: number) {
    const session = ++sessionGeneration;
    studioReplyId = ""; agentControls.reset();
    if (restartButton) restartButton.disabled = true;
    try {
      const data = await jsonRequest("/api/companion/studio/session", { pack_id: id });
      if (gen !== packGeneration || session !== sessionGeneration || state.packInfo?.id !== id) return;
      boundPack = id;
      studioReplyId = String(data.reply_id || "");
      agentControls.reset(studioReplyId); agentControls.ready();
      if (closedPanel) closedPanel.hidden = true;
      if (frame) { frame.hidden = false; frame.src = String(data.frame_url); }
      if (studioReplyId) await agentControls.hydrate();
    } catch (error) {
      if (gen === packGeneration && session === sessionGeneration) showError(error);
    } finally {
      if (gen === packGeneration && session === sessionGeneration && restartButton) restartButton.disabled = false;
    }
  }

  async function previewStd(ref: string, opts?: StudioSelectOptions) {
    const gen = packGeneration, id = state.packInfo!.id;
    const asset = await api.open({ id, rev: state.rev, manifest: state.manifest }, ref);
    if (gen !== packGeneration || state.packInfo?.id !== id) return;
    state.items.set(ref, { key: ref, kind: "clip-v2", clip: asset.document, v2Asset: asset, readOnly: true, stdRef: ref, dirty: false });
    await S.selectClip(ref, opts);
    const unpackBtn = byId("studioUnpack");
    if (unpackBtn) unpackBtn.hidden = !editable();
  }

  byId("studioFork")?.addEventListener("click", () => {
    void jsonRequest(packURL() + "/fork-local", {}).then(data => S.loadPackAndBoot(String(data.id))).catch(showError);
  });
  async function unpack(all: boolean) {
    await flush();
    const result = await jsonRequest(packURL() + "/clips-v2/unpack", all ? { all: true, overwrite: false } : { refs: [current()?.stdRef], overwrite: false });
    await reconcile();
    const keys = result.unpacked as string[];
    if (keys[0] && !all) await S.selectClip(keys[0], { focusTimeline: true });
    S.showToast(keys.length + " unpacked · " + (result.skipped as unknown[]).length + " skipped");
  }
  byId("studioUnpack")?.addEventListener("click", () => { void unpack(false).catch(showError); });
  byId("studioUnpackAll")?.addEventListener("click", () => { void unpack(true).catch(showError); });
  const seedSentinelFromStd = createSentinelSeeder({
    S, editable, packURL, getGeneration: () => packGeneration, flush, reconcile, setDrawerMode,
    createNewV2: key => createNewV2(key), flashItem: key => deck.flashItem(key), onError: showError,
  });
  (S as unknown as { seedSentinelFromStd?: (item: StudioItem) => Promise<boolean> }).seedSentinelFromStd = seedSentinelFromStd;

  const hostAction = createStudioHostActions(S, {
    previewStd, drawer: setDrawerMode, seek,
    cue(step, slot) { selectionSync.selectCue(step, slot); pose(); inspector(); },
    calibration: target => calibrationStrip.selectTarget(target),
    simulator: (event, label) => {
      simulator.focusEvent(event, label);
      const preset = SIM_PRESETS.find(p => p.id === event);
      if (preset && preset.id !== "clip_mark") void simulator.session.preset(preset).catch(showError);
    },
    export: () => modals.openExportModal(), flash: key => deck.flashItem(key),
  });

  if (frame) window.WsOverlayBroker?.registerFrame(frame);
  window.addEventListener("message", event => {
    if (event.origin !== location.origin || event.source !== frame?.contentWindow) return;
    if (hostAction(event.data, ack => frame?.contentWindow?.postMessage(ack, location.origin))) return;
    const data = event.data as Record<string, unknown> | null; if (!data) return;
    if (data.wsCompanionCompact === "before-send" && typeof data.reqId === "string") {
      const reply = (ok: boolean, error?: string) => {
        if (event.source !== frame?.contentWindow) return;
        frame?.contentWindow?.postMessage({ wsCompanionCompact: "before-send-ack", reqId: data.reqId, ok, error }, location.origin);
      };
      void flush().then(async () => { clearTimeout(contextTimer); contextTimer = 0; await context(); }).then(() => reply(true), error => { showError(error); reply(false, message(error)); });
    } else if (data.wsCompanionCompact === "save-error") showError(data.error);
    else if (data.wsCompanionCompact === "studio-state") {
      agentControls.studioState(!!data.busy);
    } else if (data.wsCompanionCompact === "agent-state" || data.wsCompanionCompact === "interrupt-result") {
      agentControls.compact(data);
    }
  });

  stopButton?.addEventListener("click", () => { void agentControls.action("stop"); });
  closeButton?.addEventListener("click", () => { void agentControls.action("close"); });
  closeButton?.addEventListener("blur", () => agentControls.resetCloseArm());
  restartButton?.addEventListener("click", () => {
    if (boundPack && editable() && !restartButton.disabled) void startSession(boundPack, packGeneration);
  });

  mountStudioChatPane(document, undefined, () => interruptHold?.cancel());
  const wave2 = mountStudioWave2(S, { seek, ...selectionSync, simulatorActive: mixerDriver.active,
    getSelection: selectionController.get, getPreviewAsset: authoring.getPreviewAsset,
    getLockedKeyframesSummary: authoring.getLockedKeyframesSummary });
  const layout = mountStudioLayout(document, state.boot.initialTab);

  return {
    snapTime: wave2.snapTime,
    syncTimelineRange: timelineRange.sync,
    limbs,
    pack, selection, time, pose, timeline, inspector, restore, flush, release, buildPayload, assertIdle,
    getSelection: selectionController.get,
    getSimulatorMixerState: () => mixerDriver.mixerState(),
    gizmoSelect(pick) {
      if (pick.kind === "cue") cuePreview.activate(-1);
      selectionSync.pick(pick); S.evaluateCurrentPose(); pose();
    },
    getPreviewAsset: authoring.getPreviewAsset,
    getPreviewTime,
    clearPreviewCue: cuePreview.clear,
    getDraftPoseState: authoring.getDraftPoseState,
    getLockedKeyframesSummary: authoring.getLockedKeyframesSummary,
    get selected_bone() { return authoring.selected_bone; },
    get selected_prop() { return authoring.selected_prop; },
    get selected_key_id() { return authoring.selected_key_id; },
    setAutoKey: authoring.actions.autoKey,
    commitDraftPose: authoring.key,
    setDrawerMode,
    async focusClip(key: string) {
      await S.selectClip(key, { focusTimeline: true });
      deck.flashItem(key);
    },
    selectGizmoTarget(target: string) {
      if (target === "laptop" || target === "smartphone" || target === "ci_badge") {
        setDrawerMode("calibration");
        calibrationStrip.selectTarget(target);
      } else if (["ik", "pole", "look", "prop", "hips"].includes(target) && selectionSync.selectTarget(target)) {
        cuePreview.activate(-1); S.evaluateCurrentPose(); pose();
      }
    },
    focusSmEvent(eventId?: string, stateLabel?: string) {
      setDrawerMode("sm");
      simulator.focusEvent(eventId, stateLabel);
    },
    openExportModal: () => modals.openExportModal(),
    flashDeckItem: (key: string) => deck.flashItem(key),
    renderDeck: () => deck.render(),
    syncCalibration: () => calibrationStrip.sync(),
    syncChrome: () => { modals.syncPackMenu(); deck.render(); drawerUi.sync(); },
    toggleLoop,
    convertV1,
    saveSettled(item, rev) { echoes.settle(item.key, item.clip, rev); },
    saved(key) {
      errors.delete(key);
      const banner = byId("studioBanner");
      if (errors.size) showError([...errors].map(([k, err]) => k + ": " + err).join("; "));
      else if (banner) banner.hidden = true;
    },
    gizmoState(dragging, commit = true) {
      const item = dragging ? current() : dragItem;
      if (!dragging && item && current() !== item) {
        drag = undefined; dragItem = undefined; authoring.boneDrag(false); authoring.clear("selection"); end(); pose(); return;
      }
      selectionSync.syncBone();
      const bone = dragging ? authoring.boneDrag(true) : selectionController.get().kind === "bone";
      if (!item?.clip || item.readOnly || (dragging && !bone && !selectionSync.canDragCue())) return;
      if (dragging) {
        dragItem = item; dragDraft = authoring.getDraftDocument();
        if (!bone) {
          const doc = authoring.getDocument() ?? item.clip;
          const { stepIndex, slot } = selectionController.get();
          cuePreview.activate(stepIndex);
          if (cuePreview.stepNeedsEval(doc, stepIndex, state.playTime)) S.evaluateCurrentPose();
          const binding = bindGizmo(doc, stepIndex, slot);
          drag = createGizmoDrag(doc, stepIndex, slot, S.stage?.getAuthorBasis(binding));
        }
        lastEdit = undefined; begin();
      } else {
        if (!commit) authoring.restoreDraftDocument(dragDraft);
        else if (drag && lastEdit) { const result = drag.finish(lastEdit); if (result.ok) authoring.previewCueDocument(result.document, drag.binding.stepIndex); else showError(result.error); }
        authoring.boneDrag(false);
        drag = undefined; dragItem = undefined; dragDraft = null; end(commit); pose();
      }
    },
    gizmoMove() {
      const item = dragItem;
      if (item && current() !== item) { authoring.clear("selection"); return; }
      if (authoring.boneMove()) return;
      const edit = S.stage?.getAuthorEdit();
      if (!item || !drag || !edit || !selectionSync.canDragCue()) return;
      lastEdit = edit; const result = drag.preview(edit);
      if (result.ok) authoring.previewCueDocument(result.document, drag.binding.stepIndex); else showError(result.error);
    },
  };
}
