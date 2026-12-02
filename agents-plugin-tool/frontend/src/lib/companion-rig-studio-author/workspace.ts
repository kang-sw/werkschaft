import { recompileStudioAsset } from "./asset.ts";
import { createStudioEchoGuard } from "./sync.ts";
import type { StudioSaveScope } from "./save.ts";
import { createStudioSaveQueue } from "./save.ts";
import { extractNumericLiterals, patchNumericLiteral, formatASTPath } from "./numbers.ts";
import { groupTimeline, selectTimelineGroup } from "./timeline.ts";
import { bindGizmo, createGizmoDrag } from "./gizmo.ts";
import type { GizmoDrag, GizmoEdit, GizmoSlot } from "./gizmo.ts";
import { serializeStudioContext } from "./context.ts";
import type { StudioTweak } from "./context.ts";
import { applyStudioPreview, parseStudioPreview } from "./preview.ts";
import { renderStudioInspector, studioButton, studioNode, studioText } from "./inspector.ts";
import type { StudioBridge, StudioItem, StudioClipAPI, StudioWorkspace } from "./bridge.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import { browserSimDeps, mountStudioSimulator } from "./sm-panel.ts";
import { createStageDriver, openForStage } from "./sm-stage-driver.ts";
import { createIntentPlayer } from "./sm-stage-player.ts";

const message = (error: unknown) => error instanceof Error ? error.message : String(error);
const etag = (value: string) => value.replace(/^"|"$/g, "");
async function jsonRequest(url: string, body?: unknown) {
  const response = await fetch(url, { credentials: "same-origin", cache: "no-store",
    ...(body === undefined ? {} : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }) });
  const data = await response.json() as Record<string, unknown>;
  if (!response.ok) throw new Error(String(data.error || "Request failed (" + response.status + ")"));
  return data;
}

export function mountStudioWorkspace(S: StudioBridge, api: StudioClipAPI): StudioWorkspace {
  const { state, history } = S;
  const byId = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;
  const frame = byId<HTMLIFrameElement>("studioChat");
  const status = byId("studioAgentStatus");
  const ambient = byId("studioAmbient");
  const library = byId("studioLibrary");
  const tweaks: StudioTweak[] = [];
  const baselines = new Map<string, ClipV2Document>();
  const errors = new Map<string, string>();
  const echoes = createStudioEchoGuard();
  // The simulator's intents play on the Studio's own 3D stage through its clip
  // selection and transport; the driver restores the owner's state afterwards.
  const driver = createStageDriver({
    has: name => state.items.get(name)?.kind === "clip-v2" || !!state.boot.stdRefs?.includes(name),
    open: openForStage(key => state.items.has(key), key => S.selectClip(key), ref => previewStd(ref)),
    snapshot: () => ({ key: state.selectedKey, playTime: state.playTime, v2Total: state.v2Total, playing: state.playing }),
    selectedKey: () => state.selectedKey,
    seek(playTime, v2Total) { state.playTime = playTime; state.v2Total = v2Total; S.evaluateCurrentPose(); },
    play: on => S.setPlaying(on),
    busy: () => gesture,
  }, (ms, fn) => { const timer = window.setTimeout(fn, ms); return () => window.clearTimeout(timer); });
  const player = createIntentPlayer(driver.deps);
  const simulator = mountStudioSimulator({ ...browserSimDeps(), player });
  let events: EventSource | undefined, packGeneration = 0, saveTimer = 0, contextTimer = 0;
  let selectedSlot: GizmoSlot = "target";
  let selectedStep = -1, displayedGroup = "", gesture = false, drag: GizmoDrag | undefined, lastEdit: GizmoEdit | undefined;
  let gestureItem: StudioItem | undefined, gestureBase: ClipV2Document | undefined, dragItem: StudioItem | undefined;
  let eventWork: Promise<void> = Promise.resolve();
  const gestureWaiters: (() => void)[] = [];
  const editable = () => S.isPackAuthorable(state.packInfo).ok;
  const packURL = () => "/api/companion/packs/" + encodeURIComponent(state.packInfo!.id);
  const current = () => S.getSelectedItem();
  const showError = (error: unknown) => S.showBanner(message(error), {
    error: true, reload: !!(error && typeof error === "object" && "reload" in error && error.reload)
  });
  const assertIdle = () => { if (gesture) throw new Error("Finish the active Studio edit before sending"); };
  const flushQueue = createStudioSaveQueue(scope => { assertIdle(); return S.saveDirtyBatch(scope); }, scope =>
    [...state.items.values()].some(item => item.dirty && !item.readOnly && (scope === "all" || item.kind === "clip-v2")) || (scope === "all" && state.calibrationDirty));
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
  }
  function install(item: StudioItem, document: ClipV2Document) {
    if (!item.v2Asset) throw new Error("Clip compile context missing");
    item.v2Asset = recompileStudioAsset(item.v2Asset, document);
    item.clip = item.v2Asset.document;
    item.diskInvalid = false;
    history.syncItemDirty(item);
    S.evaluateCurrentPose(); S.syncTopBar();
  }
  function begin() {
    const item = current(); if (!item || item.readOnly) return;
    // An edit owns the stage: simulator playback must not switch clips under it.
    // The edit's clip stays selected: nothing is restored over it.
    driver.manual(); simulator.stop();
    clearTimeout(saveTimer); gesture = true;
    gestureItem = item; gestureBase = item.clip ?? undefined;
    history.beginTx({ kind: "item", key: item.key });
  }
  function end() {
    if (!gesture) return;
    if (gestureBase && gestureItem?.clip) {
      const before = new Map(extractNumericLiterals(gestureBase).map(chip => [formatASTPath(chip.path), chip.value]));
      for (const chip of extractNumericLiterals(gestureItem.clip)) {
        const path = formatASTPath(chip.path), previous = before.get(path);
        if (previous !== undefined && previous !== chip.value) tweaks.push({ path, before: previous, after: chip.value, at: new Date().toISOString() });
      }
      if (tweaks.length > 16) tweaks.splice(0, tweaks.length - 16);
    }
    gestureItem = undefined; gestureBase = undefined;
    gesture = false; history.commitTx();
    gestureWaiters.splice(0).forEach(resolve => resolve()); S.syncTopBar();
    S.renderTimeline(); release();
  }
  async function source(raw: string) {
    const item = current(); if (!item?.v2Asset || item.readOnly) return;
    // Validate raw bytes first: JSON.parse alone conceals duplicate keys.
    const checked = item.v2Asset.engine.validateClipV2(raw, item.clip!.key);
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
    refresh(); release();
  }
  function inspector() {
    const item = current(); if (!item?.clip || item.kind !== "clip-v2") return;
    const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
    renderStudioInspector(S.ui.inspBody, item.clip, group, !!item.readOnly,
      baselines.get(item.key) ?? item.clip, item.description ?? "", !!item.expose_to_agent, {
        begin, end, source, error: showError,
        cue(index, slot = "target") { selectedStep = index; selectedSlot = slot; pose(); time(); },
        number(chip, value) {
          if (!item.clip || item.readOnly) return;
          const next = patchNumericLiteral(item.clip, chip.path, value);
          install(item, next);
        },
        metadata(description, expose) {
          history.runTx({ kind: "item", key: item.key }, () => {
            item.description = description; item.expose_to_agent = expose; history.syncItemDirty(item);
          }); S.syncTopBar(); release();
        }
      });
    displayedGroup = item.key + ":" + group?.atS;
  }
  function seek(at: number) {
    state.playTime = state.v2Total = at; S.setPlaying(false);
    S.updateTimelineTimeReadout(current()?.v2Asset?.duration ?? 0); S.evaluateCurrentPose(); inspector();
  }
  function timeline() {
    const item = current(); if (!item?.clip) return;
    const groups = groupTimeline(item.clip), duration = item.v2Asset?.duration ?? 1;
    S.ui.lane.replaceChildren();
    const ends: number[] = [], width = S.ui.lane.clientWidth || 400;
    for (const group of groups) {
      const button = studioButton(group.atS.toFixed(2) + "s" + (group.marks.length ? " · " + group.marks.map(mark => mark.name).join(" · ") : ""), () => seek(group.atS), "rs-kfc rsa-marker");
      const x = group.atS / Math.max(.01, duration) * width, half = group.marks.length ? 42 : 26;
      let row = ends.findIndex(end => end + 4 <= x - half);
      if (row < 0) row = ends.length;
      ends[row] = x + half;
      button.style.left = group.atS / Math.max(.01, duration) * 100 + "%";
      button.style.top = row * 21 + "px"; button.style.width = half * 2 + "px";
      button.title = button.textContent || "";
      button.dataset.at = String(group.atS); S.ui.lane.append(button);
    }
  }
  function time() {
    const item = current();
    if (item?.clip && item.kind === "clip-v2") {
      const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
      if (!gesture && displayedGroup !== item.key + ":" + group?.atS) inspector();
    }
    // Every pack state, a deselection included, reaches the agent's context.
    if (!contextTimer) contextTimer = window.setTimeout(() => { contextTimer = 0; void context().catch(showError); }, 180);
  }
  let contextWork: Promise<void> = Promise.resolve();
  function context(previewAck?: string): Promise<void> {
    contextWork = contextWork.catch(() => {}).then(() => postContext(previewAck));
    return contextWork;
  }
  function contextBody(packId: string, none: boolean, previewAck?: string) {
    const item = none ? undefined : current();
    const clip = item?.kind === "clip-v2" ? item.clip : undefined;
    const group = clip ? selectTimelineGroup(groupTimeline(clip), state.playTime) : undefined;
    const cue = group?.cues.find(cue => cue.stepIndex === selectedStep) ?? group?.cues[0];
    const meta = state.vrmMeta;
    return serializeStudioContext({ packId, clipKey: clip?.key ?? "", selectionState: clip ? item!.stdRef ? "std" : "pack" : "none",
      sourceKind: item?.stdRef && clip ? "std" : "pack", ...(item?.stdRef && clip ? { clipPath: item.stdRef } : {}),
      playheadS: Math.max(0, Math.min(600, state.playTime || 0)), playing: !!state.playing, durationS: item?.v2Asset?.duration ?? 0,
      selectedAtS: group?.atS ?? 0, selectedCueIndex: cue?.cueIndex ?? -1,
      selectedTarget: clip && cue ? cue.opcode + (typeof clip.steps[cue.stepIndex]?.[1] === "string" ? ":" + clip.steps[cue.stepIndex]![1] : "") : "",
      recentUserTweaks: tweaks, validationErrors: [...errors].map(([key, error]) => key + ": " + error),
      vrm: meta ? { name: meta.name ?? "", specVersion: meta.metaVersion ?? "", bones: meta.bones ?? [], expressions: meta.expressions ?? [] } : null,
      ...(previewAck ? { previewAck } : {}) });
  }
  async function postContext(previewAck?: string) {
    if (!state.packInfo || !editable()) return;
    const item = current(), clip = item?.kind === "clip-v2" ? item.clip : undefined;
    const body = contextBody(state.packInfo.id, false, previewAck);
    ambient.textContent = state.packInfo.id + " · " + (clip?.key ?? "—") + " · " + state.playTime.toFixed(2) + "s · " + tweaks.length + " tweaks";
    const response = await fetch("/api/companion/studio/context", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body });
    if (!response.ok) throw new Error("Studio context failed (" + response.status + ")");
  }
  // Unloading a pack clears its selection so the agent never reads a stale clip.
  function clearContext(packId: string) {
    try {
      void fetch("/api/companion/studio/context", { method: "POST", credentials: "same-origin", keepalive: true,
        headers: { "Content-Type": "application/json" }, body: contextBody(packId, true) }).catch(() => {});
    } catch { /* best effort */ }
  }
  let boundPack = "";
  window.addEventListener("pagehide", () => { if (boundPack) clearContext(boundPack); });
  function pose() {
    const item = current(); if (!item?.clip || item.kind !== "clip-v2") { S.stage?.setAuthorGizmo(null); return; }
    if (gesture) return;
    const group = selectTimelineGroup(groupTimeline(item.clip), state.playTime);
    if (!group?.cues.some(cue => cue.stepIndex === selectedStep)) selectedStep = group?.cues.find(cue => ["ik", "look", "hips", "prop"].includes(cue.opcode))?.stepIndex ?? -1;
    if (selectedStep < 0) { S.stage?.setAuthorGizmo(null); return; }
    const binding = bindGizmo(item.clip, selectedStep, selectedSlot);
    S.stage?.setAuthorGizmo({ ...binding, ...(item.readOnly ? { mode: "readonly" as const } : {}) }, item.clip.steps[selectedStep]);
  }
  function selection() {
    if (driver.manual(state.selectedKey)) simulator.stop();
    const item = current(); selectedStep = -1; selectedSlot = "target";
    byId("studioUnpack").hidden = !editable() || !item?.stdRef;
    if (item?.clip && !baselines.has(item.key)) baselines.set(item.key, item.clip);
    displayedGroup = ""; inspector(); pose(); time();
  }
  function restore() {
    const item = current();
    if (item?.clip && item.v2Asset) {
      try { item.v2Asset = recompileStudioAsset(item.v2Asset, item.clip); } catch (error) { showError(error); }
      // Invalid agent bytes are represented in history separately from last valid pose.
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
    const entry: Record<string, unknown> = { ...item.rawEntry, key: item.key, description: item.description ?? "", expose: !!item.expose_to_agent,
      loop: asset.loop !== null && asset.loop !== false };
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
      // A keyless pack.json event is an agent catalog edit: pull it in.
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
    if (!item) {
      item = { key, kind: "clip-v2", clip: null, v2Asset: null, saved: true,
        rawEntry: { key, description: "", expose: false }, description: "", expose_to_agent: false };
    }
    // A v2 clip bound under clips_v2.sentinels replaces the built-in placeholder.
    if (item.isSentinel && item.kind === "builtin") Object.assign(item, { kind: "clip-v2", saved: true, rawEntry: { key, description: "", expose: false }, description: "", expose_to_agent: false });
    history.beginTx({ kind: "item", key });
    item.clip = asset.document; item.v2Asset = asset; item.diskInvalid = false; item.remoteEpoch = (item.remoteEpoch ?? 0) + 1;
    state.items.set(key, item); history.commitTx(); history.recordSavedItem(item);
    errors.delete(key);
    if (errors.size) showError([...errors].map(([key, error]) => key + ": " + error).join("; "));
    else byId("studioBanner").hidden = true;
    refresh();
    try { const channel = new BroadcastChannel("ws-companion-packs"); channel.postMessage({ type: "companion-packs-changed", pack: state.packInfo!.id, rev: state.rev }); channel.close(); } catch { /* unavailable embed */ }
  }
  async function reconcile() {
    const gen = packGeneration, id = state.packInfo!.id;
    let epoch = state.revEpoch ?? 0;
    let revision = state.rev;
    const valid = () => gen === packGeneration && state.packInfo?.id === id && state.rev === revision && (state.revEpoch ?? 0) === epoch;
    const catalog = await jsonRequest("/api/companion/packs");
    if (!valid()) return;
    const packs = catalog.packs as { id: string; rev: string }[];
    const pack = packs.find(pack => pack.id === state.packInfo?.id);
    if (pack?.rev) { state.rev = revision = pack.rev; state.revEpoch = ++epoch; }
    const manifest = await jsonRequest(packURL() + "/pack.json?rev=" + encodeURIComponent(state.rev));
    if (!valid()) return;
    state.manifest = manifest;
    const v2 = manifest.clips_v2 as { actions?: { key: string }[] } | undefined;
    let metadata = false;
    for (const entry of v2?.actions ?? []) {
      if (!valid()) return;
      if (state.items.get(entry.key)?.dirty) continue;
      const asset = await api.open({ id, rev: state.rev, manifest }, entry.key);
      if (!valid()) return;
      if (state.items.get(entry.key)?.dirty) continue;
      const unloaded = state.items.get(entry.key);
      if (unloaded && !unloaded.clip) { unloaded.clip = asset.document; unloaded.v2Asset = asset; history.recordSavedItem(unloaded); continue; }
      const changed = JSON.stringify(state.items.get(entry.key)?.clip) !== JSON.stringify(asset.document);
      if (changed) {
        await applyEvent({ key: entry.key, clip: asset.document, source: "reconnect" });
        if (!valid()) return;
      }
      // Adopt catalog metadata even for unchanged bytes; a later save of a
      // stale entry would otherwise revert the agent's description or expose.
      const item = state.items.get(entry.key);
      if (item && !item.dirty && (changed || JSON.stringify(item.rawEntry) !== JSON.stringify(entry))) {
        item.rawEntry = entry; item.description = String((entry as Record<string, unknown>).description || ""); item.expose_to_agent = !!(entry as Record<string, unknown>).expose; history.recordSavedItem(item);
        metadata = true;
      }
    }
    if (metadata) refresh();
  }
  async function pack() {
    if (boundPack && boundPack !== state.packInfo?.id) clearContext(boundPack);
    boundPack = "";
    const gen = ++packGeneration; events?.close(); events = undefined;
    gesture = false; gestureItem = undefined; gestureBase = undefined; gestureWaiters.splice(0).forEach(resolve => resolve());
    clearTimeout(saveTimer); clearTimeout(contextTimer); contextTimer = 0; errors.clear(); baselines.clear(); echoes.clear(); tweaks.length = 0; eventWork = Promise.resolve();
    for (const item of state.items.values()) item.readOnly = !editable();
    byId("studioForkBanner").hidden = editable();
    frame.removeAttribute("src"); status.textContent = studioText(editable() ? "js.companion.rig_studio.author.status_connecting" : "js.companion.rig_studio.author.status_fork");
    library.replaceChildren();
    for (const group of ["motion", "pose", "hand", "fx"]) {
      const details = studioNode("details", "rsa-library-group"); details.open = group === "motion";
      details.append(studioNode("summary", "", "std:" + group));
      for (const ref of state.boot.stdRefs?.filter(ref => ref.startsWith("std:" + group + "/")) ?? []) {
        details.append(studioButton(ref.slice(ref.indexOf("/") + 1), () => { void previewStd(ref).catch(showError); }, "rsa-library-clip"));
      } library.append(details);
    }
    // liveRev: clip saves and clip-v2 SSE move state.rev; "Start from built-in" must match it.
    simulator.pack(state.packInfo ? { id: state.packInfo.id, rev: state.rev, manifest: state.manifest, editable: editable(), liveRev: () => state.rev } : null);
    if (!editable()) return;
    const id = state.packInfo!.id;
    events = new EventSource("/api/companion/studio/events?pack_id=" + encodeURIComponent(id));
    events.addEventListener("open", () => {
      eventWork = eventWork.then(async () => { if (gen === packGeneration) await reconcile(); }).catch(showError);
    });
    for (const type of ["clip-v2-updated", "clip-v2-error"]) events.addEventListener(type, event => {
      const data = JSON.parse((event as MessageEvent<string>).data) as Record<string, unknown>;
      if (gen !== packGeneration || data.pack_id !== id) return;
      if (typeof data.etag === "string") { state.rev = etag(data.etag); state.revEpoch = (state.revEpoch ?? 0) + 1; }
      eventWork = eventWork.then(async () => { if (gen === packGeneration) await applyEvent(data, type === "clip-v2-error"); }).catch(showError);
    });
    // state-machine.js revisions hot-swap the simulator's sandbox, which
    // smoke-tests them, reports to the daemon, and tells the docked stage.
    for (const type of ["state-machine-updated", "state-machine-error"]) events.addEventListener(type, event => {
      const data = JSON.parse((event as MessageEvent<string>).data) as Record<string, unknown>;
      if (gen !== packGeneration || data.pack_id !== id) return;
      // Both carry the pack revision: a rejected file still moved it.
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
            async reload() { await reconcile(); refresh(); }
          }, { clip: key => state.items.get(key)?.kind === "clip-v2", std: ref => !!state.boot.stdRefs?.includes(ref),
            duration: () => current()?.v2Asset?.duration ?? 0 });
          applied = true;
        } catch (error) { showError(error); }
        clearTimeout(contextTimer); contextTimer = 0;
        // A failed command still reports the unchanged selection but never
        // acks, so studio.preview returns acked:false instead of a false success.
        if (gen === packGeneration) await context(applied ? command.id : undefined);
      }).catch(showError);
    });
    boundPack = id;
    try {
      const data = await jsonRequest("/api/companion/studio/session", { pack_id: id });
      if (gen !== packGeneration) return;
      frame.src = String(data.frame_url); status.textContent = studioText("js.companion.rig_studio.author.status_ready");
    } catch (error) { if (gen === packGeneration) { status.textContent = message(error); showError(error); } }
  }
  async function previewStd(ref: string) {
    const gen = packGeneration, id = state.packInfo!.id;
    const asset = await api.open({ id, rev: state.rev, manifest: state.manifest }, ref);
    if (gen !== packGeneration || state.packInfo?.id !== id) return;
    state.items.set(ref, { key: ref, kind: "clip-v2", clip: asset.document, v2Asset: asset, readOnly: true, stdRef: ref, dirty: false });
    await S.selectClip(ref);
    byId("studioUnpack").hidden = !editable();
  }
  byId("studioFork").addEventListener("click", () => { void jsonRequest(packURL() + "/fork-local", {}).then(data => S.loadPackAndBoot(String(data.id))).catch(showError); });
  async function unpack(all: boolean) {
    await flush();
    const result = await jsonRequest(packURL() + "/clips-v2/unpack", all ? { all: true, overwrite: false } : { refs: [current()?.stdRef], overwrite: false });
    await reconcile();
    const keys = result.unpacked as string[];
    if (keys[0] && !all) await S.selectClip(keys[0]);
    S.showToast(keys.length + " unpacked · " + (result.skipped as unknown[]).length + " skipped");
  }
  byId("studioUnpack").addEventListener("click", () => { void unpack(false).catch(showError); });
  byId("studioUnpackAll").addEventListener("click", () => { void unpack(true).catch(showError); });
  window.addEventListener("message", event => {
    if (event.origin !== location.origin || event.source !== frame.contentWindow) return;
    const data = event.data as Record<string, unknown> | null; if (!data) return;
    if (data.wsCompanionCompact === "before-send" && typeof data.reqId === "string") {
      const reply = (ok: boolean, error?: string) => {
        if (event.source !== frame.contentWindow) return;
        frame.contentWindow?.postMessage({ wsCompanionCompact: "before-send-ack", reqId: data.reqId, ok, error }, location.origin);
      };
      void flush().then(async () => { clearTimeout(contextTimer); contextTimer = 0; await context(); }).then(() => reply(true), error => { showError(error); reply(false, message(error)); });
    } else if (data.wsCompanionCompact === "save-error") showError(data.error);
    else if (data.wsCompanionCompact === "studio-state") status.textContent = studioText(data.busy ? "js.companion.rig_studio.author.status_editing" : "js.companion.rig_studio.author.status_ready");
  });
  byId("studioChatCollapse").addEventListener("click", () => byId("studioApp").classList.toggle("rsa-chat-collapsed"));
  for (const button of document.querySelectorAll<HTMLButtonElement>("[data-studio-layout]")) button.addEventListener("click", () => { byId("studioApp").dataset.rightLayout = button.dataset.studioLayout; });
  for (const button of document.querySelectorAll<HTMLButtonElement>("[data-studio-tab]")) button.addEventListener("click", () => { byId("studioApp").dataset.rightTab = button.dataset.studioTab; });
  const resize = byId("studioChatResize");
  resize.addEventListener("pointerdown", event => {
    resize.setPointerCapture(event.pointerId);
    const move = (event: PointerEvent) => byId("studioApp").style.setProperty("--chat-w", Math.max(260, Math.min(480, innerWidth - event.clientX)) + "px");
    const end = () => { resize.removeEventListener("pointermove", move); resize.removeEventListener("pointerup", end); };
    resize.addEventListener("pointermove", move); resize.addEventListener("pointerup", end);
  });
  return { pack, selection, time, pose, timeline, inspector, restore, flush, release, buildPayload, assertIdle,
    saveSettled(item, rev) { echoes.settle(item.key, item.clip, rev); },
    saved(key) {
      errors.delete(key);
      if (errors.size) showError([...errors].map(([key, error]) => key + ": " + error).join("; "));
      else byId("studioBanner").hidden = true;
    },
    gizmoState(dragging) {
      // The drag's target is fixed when it starts; the selection may move before it ends.
      const item = dragging ? current() : dragItem;
      if (!item?.clip || item.readOnly || (dragging && selectedStep < 0)) return;
      if (dragging) {
        dragItem = item;
        const binding = bindGizmo(item.clip, selectedStep, selectedSlot);
        drag = createGizmoDrag(item.clip, selectedStep, selectedSlot, S.stage?.getAuthorBasis(binding)); lastEdit = undefined; begin();
      } else {
        if (drag && lastEdit) { const result = drag.finish(lastEdit); install(item, result.document); if (!result.ok) showError(result.error); }
        drag = undefined; dragItem = undefined; end(); pose();
      }
    },
    gizmoMove() {
      const item = dragItem; const edit = S.stage?.getAuthorEdit();
      if (!item || !drag || !edit) return;
      lastEdit = edit; const result = drag.preview(edit);
      if (result.ok) install(item, result.document); else showError(result.error);
    }
  };
}
