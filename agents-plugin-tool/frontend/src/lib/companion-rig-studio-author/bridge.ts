import type { OnionHost } from "./onion.ts";
import type { QuadCaptureInputs } from "./quad-capture.ts";
import type { PoseDraftState } from "./pose-draft.ts";
import type { HumanoidPose, BoneGizmoEdit } from "./bone-gizmo.ts";
import type { CameraView, CameraState, HumanoidFramingPoints } from "./camera-presets.ts";
import type { StudioSaveScope } from "./save.ts";
import type { StudioAsset } from "./asset.ts";
import type { LayeredMixerState } from "../companion-clip-v2/layered-mixer.ts";
import type { CompanionSpawn, MixerSpawn, SpawnAnchor } from "../companion-state-machine/types.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { GizmoBinding, GizmoEdit, GizmoSlot, GizmoTransform } from "./gizmo.ts";
import type { StudioSelection, TransformMode, TransformSpace } from "./selection-controller.ts";
import type { LimbContext } from "./limb-context.ts";
import type { LimbTransactionController } from "./limb-transaction.ts";

export type DrawerMode = "timeline-v2" | "timeline-v1" | "calibration" | "sm";

/** Stage presentation of the active V2 cue handle, derived from the Selection SoT. */
export interface AuthorGizmoView {
  /** Already clamped to the target's capability; the stage never overrides it. */
  readonly transformMode: TransformMode;
  readonly space: TransformSpace;
  /** Attach TransformControls only when the effective mode is editable for this target. */
  readonly editable: boolean;
}

/** User viewport picks only; programmatic stage calls never emit. */
export type StageGizmoPick =
  | { readonly kind: "cue"; readonly slot: GizmoSlot }
  | { readonly kind: "bone"; readonly bone: string };

/** Bounded readiness await for the stage's active sticker textures. */
export interface SpawnReadyOptions {
  /** Max wait in ms (default 2000). Expiry returns still-loading ids in
   * `pending` instead of throwing; the underlying loads are not cancelled. */
  timeoutMs?: number;
  /** Aborting stops the wait early and returns the current classification. */
  signal?: AbortSignal;
}
export interface SpawnReadyResult {
  ready: string[];
  pending: string[];
  failed: string[];
}
/** Actual renderer sprite lifecycle (placement/release), emitted by the
 * spawn renderer as instances are placed and released — including
 * same-key replacement and cap eviction, which plain mixer commands miss.
 * `seq` carries the mixer entry seq when the placement came from a mixer
 * spawn, otherwise the renderer's stable replay-local placement counter
 * (`instanceSeq`, also returned as `replaySeq`). */
export interface SpawnLifecycleEvent {
  readonly type: "placed" | "released";
  readonly reason?: string;
  readonly key: string;
  readonly id: string;
  readonly kind: string;
  readonly source: string;
  readonly assetId: string;
  readonly anchor?: SpawnAnchor;
  readonly ttlMs: number;
  readonly seq: number;
  readonly mixerSeq: number | null;
  readonly replaySeq: number;
  readonly instanceSeq: number;
}

export interface StudioSelectOptions {
  fromSimulator?: boolean;
  focusTimeline?: boolean;
}

export interface CalibrationProp {
  offset?: [number, number, number];
  rotation_deg?: [number, number, number];
  scale?: number;
}

export interface StudioCalibration {
  props?: Record<string, CalibrationProp>;
  badge?: Record<string, unknown>;
  [key: string]: unknown;
}

export interface StudioItem {
  key: string;
  kind: string;
  vrmaLoaded?: boolean;
  clip: ClipV2Document | null;
  v2Asset: StudioAsset | null;
  rawEntry?: Record<string, unknown>;
  file?: string;
  description?: string;
  expose_to_agent?: boolean;
  isSentinel?: boolean;
  readOnly?: boolean;
  diskInvalid?: boolean;
  remoteEpoch?: number;
  saved?: boolean;
  dirty?: boolean;
  stdRef?: string;
}

export interface Pack {
  id: string;
  rev?: string;
  origin?: { kind?: string };
  renderer?: string;
  name?: string;
  builtin?: boolean;
}

export interface StudioBridge {
  state: {
    packInfo: Pack | null;
    packs?: Pack[];
    activePackId?: string;
    manifest: Record<string, unknown>;
    rev: string;
    revEpoch?: number;
    items: Map<string, StudioItem>;
    selectedKey: string;
    selectedKfIdx: number;
    drawerMode?: DrawerMode;
    calibrationTarget?: string;
    calibration?: StudioCalibration;
    mode?: string;
    propId?: string;
    playTime: number;
    v2Total: number;
    playing: boolean;
    /** Playback rate, clamped 0.25–2.0; the drawer speed menu writes it. */
    speed?: number;
    vrmaPreviewLoop?: boolean;
    saving: boolean;
    calibrationDirty: boolean;
    inspectorTab?: string;
    boot: {
      agents?: boolean;
      stdRefs?: string[];
      packId?: string;
      initialTab?: string;
      activePackId?: string;
      authorURL?: string;
      theme?: string;
    };
    vrmMeta?: { name?: string; metaVersion?: string; bones?: string[]; expressions?: string[] } | null;
  };
  ui: {
    inspBody: HTMLElement;
    inspHead: HTMLElement;
    lane: HTMLElement;
    railScroll: HTMLElement;
  };
  history: {
    beginTx(meta: { kind: string; key?: string }): void;
    commitTx(): void;
    flushPendingTx(): void;
    cancelTx(): void;
    runTx(meta: { kind: string; key?: string }, fn: () => void): void;
    syncItemDirty(item: StudioItem): void;
    syncCalibrationDirty?(): boolean;
    recordSavedItem(item: StudioItem, acknowledged?: StudioItem): void;
    recordSavedCalibration?(cal: StudioCalibration): void;
  };
  stage?: {
    setSpawnContext?(context: { getPack(): unknown; getOwner(): unknown; getReplayOwner?(): unknown }): void;
    /** Dedicated replay owner context, consulted in preference to the live
     * spawn context (which is never clobbered). Pass null to restore. */
    setReplaySpawnContext?(context: { getOwner(): unknown } | null): void;
    spawn?(entries: CompanionSpawn | CompanionSpawn[], owner?: () => unknown): void;
    spawnFromMixer?(entry: MixerSpawn): void;
    /** Suspends live stage spawn ageing (the shared rAF loop skips spawns
     * while suspended) so replay can step spawns explicitly; see
     * frameSpawns. Live default is unsuspended. */
    setSpawnsSuspended?(suspended: boolean): void;
    /** Explicitly frames spawns by dtSec, bypassing suspension. Replay uses
     * this in place of the live loop's spawns.frame(dt). */
    frameSpawns?(dtSec: number): void;
    /** Guards the whole live render loop (frame driver, transport step,
     * spawns, and canvas render) while an async replay capture yields
     * between worker/readiness awaits. Unguarding requests a render. */
    setLiveRenderGuarded?(guarded: boolean): void;
    /** Bounded readiness await over active sticker textures. */
    spawnsReady?(options?: SpawnReadyOptions): Promise<SpawnReadyResult>;
    /** Registers (or clears with null) the actual-placement/release
     * lifecycle callback on the spawn renderer. */
    setSpawnLifecycle?(cb: ((event: SpawnLifecycleEvent) => void) | null): void;
    pop?(spec: { id: string; at?: string; ttlMs?: number; scale?: number }): string | null;
    clearSpawns?(reason?: string): void;
    getVrmaDuration?(): number;
    seekVrma?(time: number): void;
    setFrameDriver?(fn: ((nowMs: number) => void) | null): void;
    setPlaying?(flag: boolean, kind?: string): void;
    applyClipV2?(asset: StudioAsset, time: number, dt: number): void;
    applyClipSample?(sample: unknown, keyframe: unknown, editable: boolean): void;
    getOnionHost?(): OnionHost | undefined;
    getCaptureInputs?(): QuadCaptureInputs | undefined;
    getHumanoidPose?(): HumanoidPose;
    selectAuthorBone?(name: string | null): boolean;
    getSelectedAuthorBone?(): string | null;
    setAuthorBoneEditable?(on: boolean): void;
    setAuthorTransform?(mode: "rotate" | "translate", space: "local" | "world"): void;
    getAuthorHipsPosition?(): [number, number, number] | undefined;
    getAuthorBoneEdit?(): BoneGizmoEdit | undefined;
    setGridVisible?(on: boolean): void;
    isGridVisible?(): boolean;
    /** Joint-dot overlay for unselected bones; default off, never affects the selected bone or captures. */
    setJointDotsVisible?(on: boolean): void;
    isJointDotsVisible?(): boolean;
    setQuadView?(on: boolean): void;
    isQuadView?(): boolean;
    setCameraView?(view: CameraView): void;
    getCameraState?(): CameraState;
    getHumanoidFramingPoints?(): HumanoidFramingPoints;

    /** `view` carries the Selection SoT's clamped mode; TransformControls attaches only when view.editable. */
    setAuthorGizmo(binding: GizmoBinding | null, target?: unknown, view?: AuthorGizmoView): void;
    /** H: hides gizmo/helper rendering and picking without changing selection. */
    setHelpersVisible?(on: boolean): void;
    isHelpersVisible?(): boolean;
    /** T: show the translate TransformControls axes that camera-plane direct drag replaces by default. */
    setTransformAxesVisible?(on: boolean): void;
    isTransformAxesVisible?(): boolean;
    /** F: re-centers the orbit pivot on the attached handle or selected bone; false when nothing is selected. */
    focusSelection?(): boolean;
    getAuthorBasis(binding: GizmoBinding): GizmoTransform | undefined;
    getAuthorEdit(): GizmoEdit | undefined;
    getAuthorLimbContext?(): LimbContext | undefined;
    setCalibration?(cal: StudioCalibration): void;
    setCalibrationProp?(propId: string): void;
    getDebugState?(): { badge?: { attached?: boolean; fallback?: boolean; mode?: string }; [key: string]: unknown };
  };
  isPackAuthorable(pack: Pack | null): { ok: boolean };
  getSelectedItem(): StudioItem | null;
  showBanner(message: string, options?: { error?: boolean; reload?: boolean }): void;
  showToast(message: string): void;
  syncTopBar(): void;
  renderRail(): void;
  renderTimeline(): void;
  renderInspector(): void;
  renderExpoStrip(): void;
  evaluateCurrentPose(): void;
  updateTimelineTimeReadout(duration: number): void;
  setPlaying(value: boolean): void;
  selectClip(key: string, opts?: StudioSelectOptions): Promise<void>;
  loadPackAndBoot(id: string): Promise<void>;
  reloadPackCatalogOnly?(preferKey?: string, opts?: { preserveDirty?: boolean; replaceKey?: string }): Promise<void>;
  saveDirtyBatch(scope?: StudioSaveScope): Promise<void>;
  deleteClipFromPack?(item: StudioItem): Promise<void>;
  syncStageMode?(): void;
  setPropMode?(propId: string): void;
  setActivePackId?(id: string): void;
  notifyBroadcast?(): void;
  author?: StudioWorkspace;
}

export interface StudioWorkspace {
  /** Frame grid applies only to free scrubbing, never authored-time navigation. */
  snapTime?(time: number, duration: number): number;
  /** Stable controller for classic limb handles; state is sampled live from evaluated FK. */
  readonly limbs?: LimbTransactionController;
  getPreviewAsset?(item: StudioItem): StudioAsset | undefined;
  getPreviewTime?(item: StudioItem, total: number): number;
  clearPreviewCue?(): void;
  getDraftPoseState?(): PoseDraftState;
  getLockedKeyframesSummary?(): readonly { key_id: string; at_s: number }[];
  readonly selected_bone?: string | null;
  readonly selected_prop?: string | null;
  readonly selected_key_id?: string | null;
  setAutoKey?(on: boolean): void;
  commitDraftPose?(): void;
  /** A freshly loaded manifest may reuse its revision on the first stream open. */
  pack(initialRevision?: string): Promise<void>;
  selection(): void;
  time(): void;
  pose(): void;
  timeline(): void;
  /** Classic playhead readout hook: re-renders the `S` range overlay against the same duration
   * the playhead uses, and drops marks left over from another clip or pack. */
  syncTimelineRange?(durationSec: number): void;
  inspector(): void;
  restore(): void;
  flush(scope?: StudioSaveScope): Promise<void>;
  release(): void;
  gizmoState(dragging: boolean, commit?: boolean): void;
  gizmoMove(): void;
  /** Classic onGizmoSelect bridge: a user pick of a cue handle or bone marker in the viewport. */
  gizmoSelect?(pick: StageGizmoPick): void;
  /** Read-only snapshot of the Selection SoT for classic readers, debug state, and browser tests. */
  getSelection?(): StudioSelection;
  /** Read-only snapshot of the Event Simulator's shared layered clip mixer (layer weights, times, clips). */
  getSimulatorMixerState?(): LayeredMixerState | null;
  assertIdle(): void;
  saveSettled(item: StudioItem, rev?: string): void;
  saved(key: string): void;
  buildPayload(item: StudioItem): { clip: ClipV2Document; entry: Record<string, unknown> };
  // Phase 2A & Phase 3A workbench hooks
  setDrawerMode?(mode: DrawerMode): void;
  focusClip?(key: string): Promise<void>;
  selectGizmoTarget?(target: string): void;
  focusSmEvent?(eventId?: string, stateLabel?: string): void;
  openExportModal?(): void;
  flashDeckItem?(key: string): void;
  renderDeck?(): void;
  syncCalibration?(): void;
  syncChrome?(): void;
  toggleLoop?(): void;
  convertV1?(key: string): Promise<void>;
}

export interface StudioClipAPI {
  open(pack: { id: string; rev: string; manifest: unknown }, key: string): Promise<StudioAsset>;
}
