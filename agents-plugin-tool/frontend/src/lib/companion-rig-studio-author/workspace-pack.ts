import type {} from "../../ws-overlay-broker.ts";
import type { StudioAsset } from "./asset.ts";
import { createStudioHostActions } from "./host-actions.ts";
import type { mountStudioAgentView } from "./agent-view.ts";
import type { createStudioAuthoringController } from "./authoring-controller.ts";
import type { createStudioEchoGuard } from "./sync.ts";
import type { StudioSaveScope } from "./save.ts";
import type { createSelectionSync } from "./selection-sync.ts";
import type { StudioTweak } from "./context.ts";
import type { mountStudioContextChip } from "./studio-context-chip.ts";
import type { mountStudioCapture } from "./capture-controller.ts";
import { applyStudioPreview } from "./preview.ts";
import { openStudioEvents } from "./studio-events.ts";
import type { createStudioLoopMemory } from "./loop-memory.ts";
import { studioButton, studioNode } from "./inspector.ts";
import type { DrawerMode, StudioBridge, StudioClipAPI, StudioItem, StudioSelectOptions } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { mountStudioSimulator } from "./sm-panel.ts";
import { SIM_PRESETS } from "./sm-presets.ts";
import type { createStudioMixerDriver } from "./sm-stage-driver.ts";
import { createSentinelSeeder } from "./sentinel-seeding.ts";
import type { mountStudioDeck } from "./deck.ts";
import type { mountCalibrationStrip } from "./calibration-strip.ts";
import type { mountPackModals } from "./pack-modals.ts";
import type { mountStudioDrawer } from "./drawer.ts";
import { convertV1Clip, createNewV2Clip, jsonRequest, reconcilePackManifest, reloadStudioParents, resolveInitialTab } from "./pack-sync.ts";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);
const etag = (value: string) => value.replace(/^"|"$/g, "");
const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T | null;

type AgentView = ReturnType<typeof mountStudioAgentView>;

export interface WorkspacePackContext {
  S: StudioBridge;
  api: StudioClipAPI;
  closedPanel: HTMLElement | null;
  restartButton: HTMLButtonElement | null;
  library: HTMLElement | null;
  frame: AgentView["frame"];
  stopButton: AgentView["stopButton"];
  closeButton: AgentView["closeButton"];
  agentControls: AgentView["agentControls"];
  errors: Map<string, string>;
  baselines: Map<string, ClipV2Document>;
  loops: ReturnType<typeof createStudioLoopMemory>;
  echoes: ReturnType<typeof createStudioEchoGuard>;
  tweaks: StudioTweak[];
  mixerDriver: ReturnType<typeof createStudioMixerDriver>;
  simulator: ReturnType<typeof mountStudioSimulator>;
  authoring: ReturnType<typeof createStudioAuthoringController>;
  chip: ReturnType<typeof mountStudioContextChip>;
  captures: ReturnType<typeof mountStudioCapture>;
  modals: ReturnType<typeof mountPackModals>;
  calibrationStrip: ReturnType<typeof mountCalibrationStrip>;
  deck: ReturnType<typeof mountStudioDeck>;
  drawerUi: ReturnType<typeof mountStudioDrawer>;
  selectionSync: ReturnType<typeof createSelectionSync>;
  editable(): boolean;
  packURL(): string;
  current(): StudioItem | null;
  showError(error: unknown): void;
  setDrawerMode(mode: DrawerMode): void;
  flush(scope?: StudioSaveScope): Promise<void>;
  release(): void;
  refresh(): void;
  install(item: StudioItem, document: ClipV2Document): void;
  seek(at: number, previewCue?: boolean): void;
  pose(): void;
  inspector(): void;
  context(previewAck?: string): Promise<void>;
  clearContext(packId: string): void;
  restoreTab(): void;
  isGesture(): boolean;
  waitForGesture(): Promise<void>;
  resetGesture(): void;
  clearSaveTimer(): void;
  clearContextTimer(): void;
}

/** Owns pack/session/SSE lifecycle, host message listeners, and pack mutations. */
export function createWorkspacePack(ctx: WorkspacePackContext) {
  const {
    S, api, closedPanel, restartButton, library, frame, stopButton, closeButton, agentControls,
    errors, baselines, loops, echoes, tweaks, mixerDriver, simulator, authoring, chip, captures,
    modals, calibrationStrip, deck, drawerUi, selectionSync,
    editable, packURL, current, showError, setDrawerMode, flush, release, refresh, install,
    seek, pose, inspector, context, clearContext, restoreTab,
    isGesture, waitForGesture, resetGesture, clearSaveTimer, clearContextTimer,
  } = ctx;
  const { state, history } = S;

  let events: EventSource | undefined, packGeneration = 0, boundPack = "";
  let studioReplyId = "", sessionGeneration = 0, initialTabApplied = false;
  let eventWork: Promise<void> = Promise.resolve();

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
    // Catalog entries carry these as values derived from the clip key; the server refuses them in a PUT.
    delete entry.kind;
    delete entry.file;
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
    if (isGesture()) await waitForGesture();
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
    resetGesture();
    clearSaveTimer(); clearContextTimer(); errors.clear(); baselines.clear(); loops.clear(); echoes.clear(); tweaks.length = 0; eventWork = Promise.resolve();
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
    restoreTab();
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
        clearContextTimer();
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
      void flush().then(async () => { clearContextTimer(); await context(); }).then(() => reply(true), error => { showError(error); reply(false, message(error)); });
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

  return {
    generation: () => packGeneration,
    boundPack: () => boundPack,
    replyId: () => studioReplyId,
    clearReplyId() { studioReplyId = ""; },
    awaitEventWork: () => eventWork,
    closeEvents() { events?.close(); events = undefined; },
    reopenEventsIfBound(persisted: boolean) {
      if ((persisted || !events) && boundPack && editable() && state.packInfo?.id === boundPack) {
        openEvents(boundPack, packGeneration);
        if (studioReplyId) void agentControls.hydrate();
      }
    },
    buildPayload,
    convertV1,
    createNewV2,
    toggleLoop,
    pack,
  };
}
