import type { Rect, Size } from "../preview-region-capture.ts";

// Capture-specific bridge only. A secondary can answer a collection request,
// but cannot list, arm or receive frozen windows. IDs are transient and are
// never copied into composer payloads.
export type WindowSource = "main" | "secondary";
export type CaptureTarget = { id: number; source: WindowSource; label: string };
export type CaptureNode = {
  id: number;
  parent: number | null;
  segment: string;
  text?: string;
};
export type FrozenNode = CaptureNode & {
  rect: Rect;
  textRect?: Rect;
  // Higher ranks paint above lower ranks, independently of traversal order.
  rank: number;
};
export type FrozenDOM = {
  viewport: Size;
  nodes: FrozenNode[];
  partial: boolean;
  truncated: boolean;
};
export type CaptureContext = {
  v: 1;
  source: WindowSource | "frame";
  // Centre hit first, followed by intersecting nodes in document order.
  hits: number[];
  // Shared ancestor table. Child references point only inside the table.
  nodes: (CaptureNode & { children: number[] })[];
  partial: boolean;
  truncated: boolean;
};
export type FrozenWindow = {
  id: string;
  target: number;
  source: WindowSource;
  viewport: Size;
  png_base64: string;
  snapshot: FrozenDOM | null;
};
// "shortcut" is the host's in-app freeze key pressed from idle: target names
// the focused eligible window. It carries no capture; the shell answers it
// with capture(id, target) like a picker click, under the same guards.
// "copy" is main's relayed Cmd/Ctrl+C (bundle) or Cmd/Ctrl+Shift+C
// (image-only) during the review stage of capture id; older shells never
// send it and older frontends ignore it.
export type CopyMode = "bundle" | "image-only";
export type CaptureEvent =
  | { type: "frozen"; frame: FrozenWindow }
  | { type: "cancelled" | "failed"; id: string; reason: string }
  | { type: "shortcut"; target: number }
  | { type: "copy"; id: string; mode: CopyMode };
// Clipboard write through the Desktop shell. png <= 10 MiB, edge <= 16384,
// pixels <= 32 Mi; text (bundle mode only) <= 64 KiB UTF-8 without NUL.
// Image-only copies omit text entirely.
export type CameraCopyRequest = { png: Uint8Array | ArrayBuffer; text?: string };
export type CameraCopyResult =
  | { ok: true }
  | { ok: false; code: "unavailable" | "invalid-png" | "too-large" | "invalid-text" | "write-failed" };
export type CaptureResponder = {
  onCollect(collect: (id: string) => Promise<FrozenDOM | null>): () => void;
};
export type WindowCamera = CaptureResponder & {
  list(): Promise<CaptureTarget[]>;
  arm(id: string, target: number): Promise<boolean>;
  // Instant capture: collect and freeze target now, answering with the same
  // frozen/failed/cancelled events as an armed capture. Optional: an older
  // Desktop host lacks it and the shell falls back to arm.
  capture?(id: string, target: number): Promise<boolean>;
  // Optional OS clipboard write (capability "capture.clipboard.v1"). Never
  // required by isWindowCamera(): older Desktop hosts lack it.
  copy?(payload: CameraCopyRequest): Promise<CameraCopyResult>;
  cancel(id: string): void;
  onEvent(listener: (event: CaptureEvent) => void): () => void;
};
export type HeldRecovery = {
  id: string;
  source: "protected" | "regular";
  text: string;
  sharedText: string;
  evidence?: string;
  possiblyDelivered: boolean;
};
export type RecoveryAction = "keep" | "edit" | "discard";

export type CaptureLineageState = "none" | "ok" | "empty" | "timeout" | "unavailable";
