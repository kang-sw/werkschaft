import { mountStudioLayout } from "./layout.ts";
import { mountStudioWave2 } from "./wave2.ts";
import type { StudioAsset } from "./asset.ts";
import { createStudioAuthoringController } from "./authoring-controller.ts";
import { createWorkspaceLimbs } from "./workspace-limbs.ts";
import { mountLimbPanel } from "./limb-panel.ts";
import { renderAuthoringTimeline } from "./authoring-timeline.ts";
import { mountStudioInspectorPanel } from "./inspector-panel.ts";
import { mountStudioToolbar } from "./toolbar.ts";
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
import { mountViewportShortcuts } from "./viewport-shortcuts.ts";
import { mountTimelineRange } from "./timeline-range-controller.ts";
import { createStudioLoopMemory } from "./loop-memory.ts";
import { renderStudioInspector, studioText } from "./inspector.ts";
import type { DrawerMode, StudioBridge, StudioItem, StudioClipAPI, StudioWorkspace } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { browserSimDeps, mountStudioSimulator } from "./sm-panel.ts";
import { createStageFrameScheduler, createStudioMixerDriver } from "./sm-stage-driver.ts";
import { studioClipMarks } from "./sm-clip-mark-controls.ts";
import { createStudioSpawnPreview } from "./sm-spawn-preview.ts";
import { createIntentPlayer } from "./sm-stage-player.ts";
import { mountStudioDeck } from "./deck.ts";
import { mountCalibrationStrip } from "./calibration-strip.ts";
import { mountPackModals } from "./pack-modals.ts";
import { mountStudioDrawer } from "./drawer.ts";
import { createWorkspacePack } from "./workspace-pack.ts";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);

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

  let saveTimer = 0, contextTimer = 0;
  const selectionController = createSelectionController();
  let dragDraft: ClipV2Document | null = null;
  let displayedGroup = "", gesture = false, drag: GizmoDrag | undefined, lastEdit: GizmoEdit | undefined;
  let gestureItem: StudioItem | undefined, gestureBase: ClipV2Document | undefined, dragItem: StudioItem | undefined;
  let gestureStep: readonly unknown[] | undefined, gestureAtS = 0;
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
  let packOps!: ReturnType<typeof createWorkspacePack>;
  const { agentControls, frame, interruptHold, stopButton, closeButton } = mountStudioAgentView({
    editable, canHydrate: () => state.boot.agents !== false,
    closed: () => { packOps?.clearReplyId(); }, showError,
  });
  const assertIdle = () => { if (gesture) throw new Error("Finish the active Studio edit before sending"); };
  const flushQueue = createStudioSaveQueue(scope => { assertIdle(); return S.saveDirtyBatch(scope); }, scope =>
    [...state.items.values()].some(item => item.dirty && !item.readOnly && !item.stdRef && (scope === "all" || item.kind === "clip-v2")) || (scope === "all" && state.calibrationDirty));

  const modals = mountPackModals(S, showError);
  const calibrationStrip = mountCalibrationStrip(S);
  const deck = mountStudioDeck(S, {
    selectClip: key => S.selectClip(key, { focusTimeline: true }),
    convertV1: key => packOps.convertV1(key),
    createNewV2: key => packOps.createNewV2(key),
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
    convertV1: key => packOps.convertV1(key),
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
    try { await packOps.awaitEventWork(); assertIdle(); await flushQueue(scope); assertIdle(); } catch (error) { showError(error); throw error; }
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
    bound: () => !!state.packInfo && editable() && packOps.boundPack() === state.packInfo.id });
  const chip = mountStudioContextChip(() => reporter.snapshot());
  const captures = mountStudioCapture(S, { replyId: () => packOps.replyId(),
    prepare: async () => { assertIdle(); await packOps.awaitEventWork(); await context(); },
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
    const asset = item.v2Asset, gen = packOps.generation();
    const closure = await asset.engine.loadClipClosure(item.key, async (kind, key) => {
      if (key === item.key && kind === "v2") return raw;
      const url = kind === "std" ? "/api/companion/clips-v2/std/" + key.slice(4).split("/").map(encodeURIComponent).join("/") + ".clip2.json"
        : packURL() + (kind === "v2" ? "/clips-v2/" : "/clips/") + encodeURIComponent(key) + (kind === "v2" ? ".clip2.json" : ".clip.json") + "?rev=" + encodeURIComponent(state.rev);
      const response = await fetch(url, { credentials: "same-origin" });
      if (response.status === 404) return undefined;
      if (!response.ok) throw new Error("Dependency load failed (" + response.status + ")");
      return response.text();
    });
    if (gen !== packOps.generation() || current() !== item) throw new Error("Selection changed while validating source");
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
  window.addEventListener("pagehide", event => {
    if (event.persisted) interruptHold?.cancel();
    else interruptHold?.destroy();
    const activePack = packOps.boundPack();
    if (activePack) clearContext(activePack);
    packOps.closeEvents();
    agentControls.resetCloseArm();
  });
  window.addEventListener("pageshow", event => {
    packOps.reopenEventsIfBound(event.persisted);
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

  packOps = createWorkspacePack({
    S, api, closedPanel, restartButton, library, frame, stopButton, closeButton, agentControls,
    errors, baselines, loops, echoes, tweaks, mixerDriver, simulator, authoring, chip, captures,
    modals, calibrationStrip, deck, drawerUi, selectionSync,
    editable, packURL, current, showError, setDrawerMode, flush, release, refresh, install,
    seek, pose, inspector, context, clearContext,
    restoreTab: () => layout.restoreTab(),
    isGesture: () => gesture,
    waitForGesture: () => gesture ? new Promise<void>(resolve => gestureWaiters.push(resolve)) : Promise.resolve(),
    resetGesture() {
      gesture = false; gestureItem = undefined; gestureBase = undefined;
      gestureWaiters.splice(0).forEach(resolve => resolve());
    },
    clearSaveTimer: () => clearTimeout(saveTimer),
    clearContextTimer() { clearTimeout(contextTimer); contextTimer = 0; },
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
    pack: packOps.pack, selection, time, pose, timeline, inspector, restore, flush, release,
    buildPayload: packOps.buildPayload, assertIdle,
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
    toggleLoop: packOps.toggleLoop,
    convertV1: packOps.convertV1,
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
