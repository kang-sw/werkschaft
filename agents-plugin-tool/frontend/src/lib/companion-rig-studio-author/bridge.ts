import type { StudioSaveScope } from "./save.ts";
import type { StudioAsset } from "./asset.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
import type { GizmoBinding, GizmoEdit, GizmoTransform } from "./gizmo.ts";
export interface StudioItem {
  key: string;
  kind: string;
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
export interface Pack { id: string; rev?: string; origin?: { kind?: string }; renderer?: string; name?: string }
export interface StudioBridge {
  state: {
    packInfo: Pack | null; manifest: Record<string, unknown>; rev: string; revEpoch?: number;
    items: Map<string, StudioItem>; selectedKey: string; selectedKfIdx: number;
    playTime: number; v2Total: number; playing: boolean; saving: boolean;
    calibrationDirty: boolean; inspectorTab: string;
    boot: { stdRefs?: string[]; packId?: string };
    vrmMeta?: { name?: string; metaVersion?: string; bones?: string[]; expressions?: string[] } | null;
  };
  ui: { inspBody: HTMLElement; inspHead: HTMLElement; lane: HTMLElement; railScroll: HTMLElement };
  history: {
    beginTx(meta: { kind: string; key: string }): void;
    commitTx(): void; flushPendingTx(): void; cancelTx(): void;
    runTx(meta: { kind: string; key: string }, fn: () => void): void;
    syncItemDirty(item: StudioItem): void;
    recordSavedItem(item: StudioItem, acknowledged?: StudioItem): void;
  };
  stage?: {
    setAuthorGizmo(binding: GizmoBinding | null, target?: unknown): void;
    getAuthorBasis(binding: GizmoBinding): GizmoTransform | undefined;
    getAuthorEdit(): GizmoEdit | undefined;
  };
  isPackAuthorable(pack: Pack | null): { ok: boolean };
  getSelectedItem(): StudioItem | null;
  showBanner(message: string, options?: { error?: boolean; reload?: boolean }): void;
  showToast(message: string): void;
  syncTopBar(): void; renderRail(): void; renderTimeline(): void;
  renderInspector(): void; renderExpoStrip(): void;
  evaluateCurrentPose(): void; updateTimelineTimeReadout(duration: number): void;
  setPlaying(value: boolean): void;
  selectClip(key: string): Promise<void>;
  loadPackAndBoot(id: string): Promise<void>;
  saveDirtyBatch(scope?: StudioSaveScope): Promise<void>;
  author?: StudioWorkspace;
}
export interface StudioWorkspace {
  pack(): Promise<void>; selection(): void; time(): void; pose(): void;
  timeline(): void; inspector(): void; restore(): void;
  flush(scope?: StudioSaveScope): Promise<void>; release(): void;
  gizmoState(dragging: boolean): void; gizmoMove(): void;
  assertIdle(): void;
  saveSettled(item: StudioItem, rev?: string): void;
  saved(key: string): void;
  buildPayload(item: StudioItem): { clip: ClipV2Document; entry: Record<string, unknown> };
}
export interface StudioClipAPI {
  open(pack: { id: string; rev: string; manifest: unknown }, key: string): Promise<StudioAsset>;
}
