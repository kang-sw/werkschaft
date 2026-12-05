import { createStudioAuthoringController } from "./authoring-controller.ts";
import { renderAuthoringTimeline } from "./authoring-timeline.ts";
import { mountStudioInspectorPanel } from "./inspector-panel.ts";
import { mountStudioToolbar } from "./toolbar.ts";
import { createStudioHostActions } from "./host-actions.ts";
import { mountStudioAgentView, mountStudioChatPane } from "./agent-view.ts";
import { recompileStudioAsset } from "./asset.ts";
import { createStudioEchoGuard } from "./sync.ts";
import type { StudioSaveScope } from "./save.ts";
import { createStudioSaveQueue } from "./save.ts";
import { extractNumericLiterals, formatASTPath } from "./numbers.ts";
import { stepOptions } from "./ast.ts";
import { groupTimeline, selectTimelineGroup } from "./timeline.ts";
import { bindGizmo, createGizmoDrag } from "./gizmo.ts";
import type { GizmoDrag, GizmoEdit, GizmoSlot } from "./gizmo.ts";
import { createWorkspaceContext } from "./context.ts";
import { mountStudioContextChip } from "./studio-context-chip.ts";
import { mountStudioCapture } from "./capture-controller.ts";
import type { StudioTweak } from "./context.ts";
import { applyStudioPreview, parseStudioPreview } from "./preview.ts";
import { renderStudioInspector, studioButton, studioNode, studioText } from "./inspector.ts";
import type { DrawerMode, StudioBridge, StudioItem, StudioClipAPI, StudioSelectOptions, StudioWorkspace } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { browserSimDeps, mountStudioSimulator } from "./sm-panel.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import { createStageDriver, openForStage } from "./sm-stage-driver.ts";
import { createIntentPlayer } from "./sm-stage-player.ts";
import { mountStudioDeck } from "./deck.ts";
import { mountCalibrationStrip } from "./calibration-strip.ts";
import { mountPackModals } from "./pack-modals.ts";
import { mountStudioDrawer } from "./drawer.ts";
import { convertV1Clip, createNewV2Clip, jsonRequest, reconcilePackManifest, resolveInitialTab } from "./pack-sync.ts";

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
  const rememberedLoops = new Map<string, [number, number]>();
  const errors = new Map<string, string>();
  const echoes = createStudioEchoGuard();

  const partialLoop = (loop: ClipV2Document["loop"]): [number, number] | undefined => {
    if (!Array.isArray(loop)) return undefined;
    const [start, end] = loop;
    return Number.isFinite(start) && Number.isFinite(end) && start < end ? [start, end] : undefined;
  };
  const loopForDuration = (range: [number, number] | undefined, duration: number): [number, number] | undefined => {
    if (!range || !range.every(Number.isFinite)) return undefined;
    const start = Math.max(0, Math.min(range[0], duration));
    const end = Math.max(0, Math.min(range[1], duration));
    return start < end ? [start, end] : undefined;
  };

  // (1994) Simulator playback passes { fromSimulator: true } so Mode D stays pinned.
  const driver = createStageDriver({
    has: name => state.items.get(name)?.kind === "clip-v2" || !!state.boot.stdRefs?.includes(name),
    open: openForStage(
      key => state.items.has(key),
      key => S.selectClip(key, { fromSimulator: true }),
      ref => previewStd(ref, { fromSimulator: true }),
    ),
    snapshot: () => ({ key: state.selectedKey, playTime: state.playTime, v2Total: state.v2Total, playing: state.playing }),
    selectedKey: () => state.selectedKey,
    seek(playTime, v2Total) {
      state.playTime = playTime; state.v2Total = v2Total;
      rebindSelectionForPlayhead();
      if (!gesture) pose();
      S.evaluateCurrentPose();
    },
    play: on => S.setPlaying(on),
    busy: () => gesture,
  }, (ms, fn) => { const timer = window.setTimeout(fn, ms); return () => window.clearTimeout(timer); });
  const player = createIntentPlayer(driver.deps);
  const simulator = mountStudioSimulator({ ...browserSimDeps(), player });

  let events: EventSource | undefined, packGeneration = 0, saveTimer = 0, contextTimer = 0;
  let selectedSlot: GizmoSlot = "target";
  let selectedStep = -1, displayedGroup = "", gesture = false, drag: GizmoDrag | undefined, lastEdit: GizmoEdit | undefined;
  let gestureItem: StudioItem | undefined, gestureBase: ClipV2Document | undefined, dragItem: StudioItem | undefined;
  let gestureStep: readonly unknown[] | undefined, gestureAtS = 0, gestureSourceAtS = 0, gestureCueOrdinal = -1;
  let eventWork: Promise<void> = Promise.resolve();
  let initialTabApplied = false;
  const gestureWaiters: (() => void)[] = [];

  const editable = () => S.isPackAuthorable(state.packInfo).ok;
  const packURL = () => "/api/companion/packs/" + encodeURIComponent(state.packInfo!.id);
  const current = () => S.getSelectedItem();
  const showError = (error: unknown) => S.showBanner(message(error), {
    error: true, reload: !!(error && typeof error === "object" && "reload" in error && error.reload),
  });
  let studioReplyId = "", sessionGeneration = 0;
  const { agentControls, frame, interruptButton, stopButton, closeButton } = mountStudioAgentView({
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
    setDrawerMode: mode => setDrawerMode(mode),
    convertV1: key => convertV1(key),
    createNewV2: key => createNewV2(key),
    openVrmModal: file => modals.openVrmModal(file),
    getSimStatus: () => simulator.getStatus(),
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
  simulator.onStatusChange(() => { deck.render(); drawerUi.sync(); });

  function setDrawerMode(nextMode: DrawerMode): void {
    const prev = state.drawerMode;
    drawerUi.closePopovers();
    if (prev === "sm" && nextMode !== "sm") simulator.stop();
    state.drawerMode = nextMode;
    inspectorPanel.sync();
    if (nextMode === "calibration") {
      S.stage?.setAuthorGizmo?.(null);
      const target = state.calibrationTarget || "laptop";
      state.calibrationTarget = target;
      S.stage?.setCalibrationProp?.(target);
      calibrationStrip.sync();
      if (target !== "ci_badge") {
        if (state.propId === "none") S.setPropMode?.(target === "smartphone" ? "smartphone" : "laptop");
        S.setGizmoMode?.("prop");
      } else {
        S.syncStageMode?.();
      }
    } else if (nextMode === "sm") {
      S.stage?.setAuthorGizmo?.(null);
      S.stage?.setCalibrationProp?.("none");
      S.syncStageMode?.();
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
    history.syncItemDirty(item);
    S.evaluateCurrentPose(); S.syncTopBar();
  }
  const authoring = createStudioAuthoringController(S, { install, refresh, release, seek, changed: time });
  const reporter = createWorkspaceContext(S, authoring, { selectedStep: () => selectedStep, tweaks, errors,
    bound: () => !!state.packInfo && editable() && boundPack === state.packInfo.id });
  const chip = mountStudioContextChip(() => reporter.snapshot());
  const captures = mountStudioCapture(S, { replyId: () => studioReplyId,
    prepare: async () => { await flush(); await context(); }, captured: chip.captured, error: showError });
  mountStudioToolbar(S, { transform: authoring.transform, pose: authoring.poseAction, key: authoring.key });

  function begin() {
    const item = current(); if (!item || item.readOnly) return;
    driver.manual(); simulator.stop();
    clearTimeout(saveTimer); gesture = true;
    gestureItem = item; gestureBase = item.clip ?? undefined;
    gestureStep = selectedStep >= 0 ? item.clip?.steps[selectedStep] : undefined;
    gestureAtS = Math.round(state.playTime * 1000) / 1000;
    const group = item.clip ? selectTimelineGroup(groupTimeline(item.clip), gestureAtS) : undefined;
    const identity = gestureStep ? cueIdentity(gestureStep) : "";
    gestureSourceAtS = group?.cues.some(cue => cue.stepIndex === selectedStep) ? group.atS : gestureAtS;
    gestureCueOrdinal = identity && group ? group.cues.filter(cue => cueIdentity(item.clip!.steps[cue.stepIndex]!) === identity)
      .findIndex(cue => cue.stepIndex === selectedStep) : -1;
    history.beginTx({ kind: "item", key: item.key });
    authoring.beginEdit();
  }
  function end() {
    if (!gesture) return;
    authoring.endEdit();
    if (gestureBase && gestureItem?.clip) {
      const before = new Map(extractNumericLiterals(gestureBase).map(chip => [formatASTPath(chip.path), chip.value]));
      for (const chip of extractNumericLiterals(gestureItem.clip)) {
        const path = formatASTPath(chip.path), previous = before.get(path);
        if (previous !== undefined && previous !== chip.value) tweaks.push({ path, before: previous, after: chip.value, at: new Date().toISOString() });
      }
      recordWrappedOffsetTweaks(gestureItem.clip, gestureStep, gestureAtS, gestureSourceAtS, gestureCueOrdinal);
      if (tweaks.length > 16) tweaks.splice(0, tweaks.length - 16);
    }
    gestureItem = undefined; gestureBase = undefined; gestureStep = undefined; gestureAtS = 0; gestureSourceAtS = 0; gestureCueOrdinal = -1;
    gesture = false; history.commitTx();
    gestureWaiters.splice(0).forEach(resolve => resolve()); S.syncTopBar();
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
    const range = partialLoop(checked.document.loop);
    if (range) rememberedLoops.set(item.key, range); else if (checked.document.loop !== false) rememberedLoops.delete(item.key);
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
    inspectorPanel.sync();
    authoring.sync();
    const item = current(); if (!item?.clip || item.kind !== "clip-v2") return;
    const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
    renderStudioInspector(S.ui.inspBody, authoring.getDocument() ?? item.clip, group, !!item.readOnly,
      baselines.get(item.key) ?? item.clip, item.description ?? "", !!item.expose_to_agent, {
        begin, end, source, error: showError,
        cue(index, slot = "target") { S.stage?.selectAuthorBone?.(null); selectedStep = index; selectedSlot = slot; pose(); time(); },
        number(chip, value) {
          if (!item.clip || item.readOnly) return;
          authoring.number(chip, value);
        },
        metadata: updateItemMetadata,
      }, { compact: true });
    displayedGroup = item.key + ":" + group?.atS;
    drawerUi.sync();
  }

  function seek(at: number) {
    state.playTime = state.v2Total = at; S.setPlaying(false);
    rebindSelectionForPlayhead();
    S.updateTimelineTimeReadout(current()?.v2Asset?.duration ?? 0); S.evaluateCurrentPose(); pose(); inspector();
  }

  function timeline() {
    authoring.sync();
    renderAuthoringTimeline(S, seek, authoring.retime, authoring.getLockedKeyframesSummary());
  }

  function time() {
    authoring.sync();
    chip.sync();
    const item = current();
    if (item?.clip && item.kind === "clip-v2") {
      const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
      const previousStep = selectedStep;
      rebindSelectionForPlayhead();
      if (!gesture && previousStep !== selectedStep) pose();
      if (!gesture && displayedGroup !== item.key + ":" + group?.atS) inspector();
    }
    if (!contextTimer) contextTimer = window.setTimeout(() => { contextTimer = 0; void context().catch(showError); }, 180);
  }

  function context(previewAck?: string): Promise<void> {
    chip.sync();
    return reporter.post(previewAck);
  }
  const clearContext = reporter.clear;
  let boundPack = "";
  window.addEventListener("pagehide", () => {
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
    if (state.drawerMode === "calibration") { S.stage?.setAuthorGizmo(null); return; }
    const item = current(); if (!item?.clip || item.kind !== "clip-v2") { S.stage?.setAuthorGizmo(null); return; }
    if (gesture) return;
    authoring.sync();
    if (S.stage?.getSelectedAuthorBone?.()) return;
    const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
    if (!group?.cues.some(cue => cue.stepIndex === selectedStep)) selectedStep = group?.cues.find(cue => ["ik", "look", "hips", "prop"].includes(cue.opcode))?.stepIndex ?? -1;
    if (selectedStep < 0) { S.stage?.setAuthorGizmo(null); return; }
    const binding = bindGizmo(item.clip, selectedStep, selectedSlot);
    S.stage?.setAuthorGizmo({ ...binding, ...(item.readOnly ? { mode: "readonly" as const } : {}) }, item.clip.steps[selectedStep]);
  }

  function rebindSelectionForPlayhead() {
    const item = current();
    if (!item?.clip || item.kind !== "clip-v2") { selectedStep = -1; return; }
    const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
    if (selectedStep >= 0 && !group?.cues.some(cue => cue.stepIndex === selectedStep)) selectedStep = -1;
  }

  function cueIdentity(step: readonly unknown[]): string {
    return JSON.stringify([step[0], step[1]]);
  }

  function recordWrappedOffsetTweaks(afterDocument: ClipV2Document, editedStep: readonly unknown[] | undefined,
      editedAtS: number, sourceAtS: number, editedCueOrdinal: number) {
    const equal = (left: unknown, right: unknown) => JSON.stringify(left) === JSON.stringify(right);
    const vector = (value: unknown): value is [number, number, number] => Array.isArray(value) && value.length === 3 &&
      value.every(component => typeof component === "number" && Number.isFinite(component));
    if (!editedStep) return;
    const beforeOptions = stepOptions(editedStep);
    const beforeOffset = beforeOptions?.value.offset;
    if (!beforeOptions || !Object.hasOwn(beforeOptions.value, "offset")) return;
    const identity = cueIdentity(editedStep);
    const group = groupTimeline(afterDocument).find(candidate => candidate.atS === editedAtS);
    const candidates = (group?.cues ?? []).filter(cue => {
      const step = afterDocument.steps[cue.stepIndex];
      const options = step ? stepOptions(step) : undefined;
      const offset = options?.value.offset;
      return !!step && cueIdentity(step) === identity && options && Object.hasOwn(options.value, "offset") &&
        Array.isArray(offset) && offset[0] === "add" && offset.length === 3 && vector(offset[2]) && equal(offset[1], beforeOffset);
    });
    const candidate = candidates[group && group.atS !== sourceAtS && candidates.length === 1
      ? 0 : editedCueOrdinal >= 0 ? editedCueOrdinal : 0];
    if (!candidate) return;
    const stepIndex = candidate.stepIndex;
    const afterStep = afterDocument.steps[stepIndex]!;
    const afterOptions = stepOptions(afterStep), afterOffset = afterOptions?.value.offset;
    if (!afterOptions || !Object.hasOwn(afterOptions.value, "offset") || !Array.isArray(afterOffset) ||
        afterOffset[0] !== "add" || afterOffset.length !== 3 || !vector(afterOffset[2]) || !equal(afterOffset[1], beforeOffset)) return;
    // An existing trailing add keeps its AST paths, so the ordinary exact-path
    // diff already records it; only a newly introduced wrapper needs fallback paths.
    if (Array.isArray(beforeOffset) && beforeOffset[0] === "add" && beforeOffset.length === 3 && vector(beforeOffset[2])) return;
    const offsetPath = ["steps", stepIndex, afterOptions.index, "offset"] as const;
    afterOffset[2].forEach((value, index) => {
      if (value !== 0) tweaks.push({ path: formatASTPath([...offsetPath, 2, index]), before: 0, after: value, at: new Date().toISOString() });
    });
  }

  function selection() {
    authoring.sync();
    const manual = driver.manual(state.selectedKey);
    if (manual) simulator.stop();
    const item = current(); selectedStep = -1; selectedSlot = "target";
    drawerUi.resetDeleteArm();
    const unpackBtn = byId("studioUnpack");
    if (unpackBtn) unpackBtn.hidden = !editable() || !item?.stdRef;
    if (item?.kind === "clip-v2" && item.clip && !baselines.has(item.key)) baselines.set(item.key, item.clip);
    if (manual && state.drawerMode !== "calibration" && state.drawerMode !== "sm") {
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

  async function applyEvent(data: Record<string, unknown>, invalid = false) {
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
    let asset;
    if (item?.v2Asset) {
      const checked = item.v2Asset.engine.validateClipV2(JSON.stringify(document), key);
      const previous = item.v2Asset.engine.validateClipV2(JSON.stringify(item.clip), key);
      if (JSON.stringify(checked.refs) === JSON.stringify(previous.refs)) asset = recompileStudioAsset(item.v2Asset, document);
    }
    asset ??= await api.open({ id, rev: state.rev, manifest: state.manifest }, key);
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
    const range = partialLoop(asset.document.loop);
    if (range) rememberedLoops.set(key, range); else rememberedLoops.delete(key);
    errors.delete(key);
    authoring.external(key);
    const banner = byId("studioBanner");
    if (errors.size) showError([...errors].map(([k, err]) => k + ": " + err).join("; "));
    else if (banner) banner.hidden = true;
    refresh();
    try { const channel = new BroadcastChannel("ws-companion-packs"); channel.postMessage({ type: "companion-packs-changed", pack: state.packInfo!.id, rev: state.rev }); channel.close(); } catch { /* unavailable embed */ }
  }

  const reconcile = async () => {
    await reconcilePackManifest({
      S, api, packURL, getGeneration: () => packGeneration, applyEvent, refresh,
      onReload: key => rememberedLoops.delete(key),
      onDelete: key => rememberedLoops.delete(key),
    });
    for (const key of rememberedLoops.keys()) if (!state.items.has(key)) rememberedLoops.delete(key);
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
    let nextLoop: ClipV2Document["loop"];
    if (item.clip.loop) {
      const range = partialLoop(item.clip.loop);
      if (range) rememberedLoops.set(item.key, range);
      else if (item.clip.loop !== true) rememberedLoops.delete(item.key);
      nextLoop = false;
    } else {
      const range = loopForDuration(rememberedLoops.get(item.key), dur);
      if (range) {
        rememberedLoops.set(item.key, range);
        nextLoop = range;
      } else {
        rememberedLoops.delete(item.key);
        nextLoop = [0, Number(dur.toFixed(3))];
      }
    }
    const nextDoc: ClipV2Document = { ...item.clip, loop: nextLoop };
    history.runTx({ kind: "item", key: item.key }, () => { install(item, nextDoc); });
    S.renderTimeline();
    release();
  }

  async function pack() {
    // A simulator snapshot belongs to the previous pack; never restore it here.
    authoring.clear("pack");
    chip.reset();
    driver.manual(); simulator.stop();
    if (boundPack && boundPack !== state.packInfo?.id) clearContext(boundPack);
    boundPack = "";
    const gen = ++packGeneration; events?.close(); events = undefined;
    sessionGeneration++;
    studioReplyId = ""; agentControls.reset();
    if (closedPanel) closedPanel.hidden = true;
    if (restartButton) restartButton.disabled = false;
    gesture = false; gestureItem = undefined; gestureBase = undefined; gestureWaiters.splice(0).forEach(resolve => resolve());
    clearTimeout(saveTimer); clearTimeout(contextTimer); contextTimer = 0; errors.clear(); baselines.clear(); rememberedLoops.clear(); echoes.clear(); tweaks.length = 0; eventWork = Promise.resolve();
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
    if (state.drawerMode === "calibration" || state.drawerMode === "sm") setDrawerMode(state.drawerMode);
    else { drawerUi.sync(); deck.render(); }

    if (!editable()) return;
    const id = state.packInfo!.id;
    openEvents(id, gen);
    await startSession(id, gen);
  }

  function openEvents(id: string, gen: number) {
    events?.close();
    events = new EventSource("/api/companion/studio/events?pack_id=" + encodeURIComponent(id));
    captures.listen(events, () => gen === packGeneration && state.packInfo?.id === id);
    events.addEventListener("open", () => {
      eventWork = eventWork.then(async () => { if (gen === packGeneration) await reconcile(); }).catch(showError);
    });
    for (const type of ["clip-v2-updated", "clip-v2-error"]) events.addEventListener(type, event => {
      const data = JSON.parse((event as MessageEvent<string>).data) as Record<string, unknown>;
      if (gen !== packGeneration || data.pack_id !== id) return;
      if (typeof data.etag === "string") { state.rev = etag(data.etag); state.revEpoch = (state.revEpoch ?? 0) + 1; }
      eventWork = eventWork.then(async () => { if (gen === packGeneration) await applyEvent(data, type === "clip-v2-error"); }).catch(showError);
    });
    for (const type of ["state-machine-updated", "state-machine-error"]) events.addEventListener(type, event => {
      const data = JSON.parse((event as MessageEvent<string>).data) as Record<string, unknown>;
      if (gen !== packGeneration || data.pack_id !== id) return;
      if (typeof data.etag === "string") { state.rev = etag(data.etag); state.revEpoch = (state.revEpoch ?? 0) + 1; }
      if (type === "state-machine-error") simulator.error(String(data.error || data.path || type), state.rev);
      else if (typeof data.etag === "string") simulator.updated(state.rev);
    });
    events.addEventListener("studio-preview", event => {
      const command = parseStudioPreview((event as MessageEvent<string>).data, id, Date.now());
      if (!command || gen !== packGeneration) return;
      eventWork = eventWork.then(async () => {
        if (gen !== packGeneration) return;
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
        if (gen === packGeneration) await context(applied ? command.id : undefined);
      }).catch(showError);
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

  // ── Static Event Bindings ──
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
  let seedingSentinel = false;
  (S as unknown as { seedSentinelFromStd?: (item: StudioItem) => Promise<boolean> }).seedSentinelFromStd = async item => {
    if (!item || !state.packInfo || !editable() || seedingSentinel) return false;
    const packId = state.packInfo.id;
    const url = packURL();
    const gen = packGeneration;
    const stale = () => gen !== packGeneration || state.packInfo?.id !== packId;
    const seeds = (globalThis as { window?: { WsCompanion?: { rigStudio?: { SENTINEL_STD_SEED?: Record<string, string> } } } })
      .window?.WsCompanion?.rigStudio?.SENTINEL_STD_SEED;
    const stdRef = seeds?.[item.key];
    seedingSentinel = true;
    try {
      if (stdRef) {
        await flush();
        if (stale() || !editable()) return false;
        const epoch = state.revEpoch ?? 0;
        const result = await jsonRequest(url + "/clips-v2/unpack", {
          refs: [stdRef],
          sentinel: item.key,
          overwrite: false,
        });
        if (stale()) return false;
        const skipped = Array.isArray(result.skipped)
          ? result.skipped as Array<{ ref?: string; key?: string; reason?: string }>
          : [];
        const unpacked = Array.isArray(result.unpacked) ? result.unpacked.map(String) : [];
        if (skipped.length > 0) {
          throw new Error(String(skipped[0]?.reason || "Sentinel seed skipped"));
        }
        if (!unpacked.includes(item.key)) {
          throw new Error("Sentinel override was not unpacked: " + item.key);
        }
        const nextRev = (result.pack as { rev?: string } | undefined)?.rev;
        if (nextRev && (state.revEpoch ?? 0) === epoch) {
          state.rev = nextRev;
          state.revEpoch = epoch + 1;
        }
        await reconcile();
        if (stale()) return false;
        await S.selectClip(item.key, { focusTimeline: true });
        if (stale()) return false;
        setDrawerMode("timeline-v2");
        deck.flashItem(item.key);
        S.notifyBroadcast?.();
        return true;
      }
      await createNewV2(item.key);
      return !stale();
    } catch (error) {
      if (!stale()) showError(error);
      return false;
    } finally {
      seedingSentinel = false;
    }
  };

  const hostAction = createStudioHostActions(S, {
    previewStd, drawer: setDrawerMode, seek,
    cue(step, slot) { S.stage?.selectAuthorBone?.(null); selectedStep = step; selectedSlot = slot; pose(); inspector(); },
    calibration: target => calibrationStrip.selectTarget(target),
    simulator: (event, label) => {
      simulator.focusEvent(event, label);
      const preset = SIM_PRESETS.find(p => p.id === event);
      if (preset) void simulator.session.preset(preset).catch(showError);
    },
    export: () => modals.openExportModal(), flash: key => deck.flashItem(key),
  });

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

  interruptButton?.addEventListener("click", () => { void agentControls.action("interrupt"); });
  stopButton?.addEventListener("click", () => { void agentControls.action("stop"); });
  closeButton?.addEventListener("click", () => { void agentControls.action("close"); });
  closeButton?.addEventListener("blur", () => agentControls.resetCloseArm());
  restartButton?.addEventListener("click", () => {
    if (boundPack && editable() && !restartButton.disabled) void startSession(boundPack, packGeneration);
  });

  mountStudioChatPane();

  return {
    pack, selection, time, pose, timeline, inspector, restore, flush, release, buildPayload, assertIdle,
    getPreviewAsset: authoring.getPreviewAsset,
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
      } else if (target === "ik" || target === "pole" || target === "look" || target === "prop") {
        S.stage?.selectAuthorBone?.(null);
        S.setGizmoMode?.(target);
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
    gizmoState(dragging) {
      const item = dragging ? current() : dragItem;
      if (!dragging && item && current() !== item) {
        drag = undefined; dragItem = undefined; authoring.boneDrag(false); authoring.clear("selection"); end(); pose(); return;
      }
      const bone = dragging ? authoring.boneDrag(true) : !!S.stage?.getSelectedAuthorBone?.();
      if (!item?.clip || item.readOnly || (dragging && selectedStep < 0 && !bone)) return;
      if (dragging) {
        dragItem = item;
        if (!bone) {
          const doc = authoring.getDocument() ?? item.clip;
          const binding = bindGizmo(doc, selectedStep, selectedSlot);
          drag = createGizmoDrag(doc, selectedStep, selectedSlot, S.stage?.getAuthorBasis(binding));
        }
        lastEdit = undefined; begin();
      } else {
        if (drag && lastEdit) { const result = drag.finish(lastEdit); if (result.ok) authoring.previewCueDocument(result.document, selectedStep); else showError(result.error); }
        authoring.boneDrag(false);
        drag = undefined; dragItem = undefined; end(); pose();
      }
    },
    gizmoMove() {
      const item = dragItem;
      if (item && current() !== item) { authoring.clear("selection"); return; }
      if (authoring.boneMove()) return;
      const edit = S.stage?.getAuthorEdit();
      if (!item || !drag || !edit) return;
      lastEdit = edit; const result = drag.preview(edit);
      if (result.ok) authoring.previewCueDocument(result.document, selectedStep); else showError(result.error);
    },
  };
}
