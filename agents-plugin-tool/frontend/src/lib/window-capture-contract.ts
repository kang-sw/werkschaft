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
export type CaptureEvent =
  | { type: "frozen"; frame: FrozenWindow }
  | { type: "cancelled" | "failed"; id: string; reason: string };
export type CaptureResponder = {
  onCollect(collect: (id: string) => Promise<FrozenDOM | null>): () => void;
};
export type WindowCamera = CaptureResponder & {
  list(): Promise<CaptureTarget[]>;
  arm(id: string, target: number): Promise<boolean>;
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
