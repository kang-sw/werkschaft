// Message protocol between the conversation-motion DOM adapter
// (internal/wsdashboard/assets/dashboard-conv-motion.js) and the DOM-free
// motion engine (core.ts driven by runner.ts).
//
// Every payload is plain structured-clone-safe data, so the same messages can
// cross a DedicatedWorker boundary. The local main-thread port
// (local-port.ts) delivers them synchronously; a worker port delivers them
// asynchronously and transfers the canvas as an OffscreenCanvas.
//
// The adapter owns every DOM read (geometry, theme, visibility) and every DOM
// write (classList, WAAPI, overlay visibility). The engine owns simulation,
// particle state and canvas raster, and reports back through outbound events.

/** Bumped whenever a message shape changes incompatibly. */
export const CONV_MOTION_PROTOCOL_VERSION = 1;

export const CONV_MOTION_INBOUND_TYPES = Object.freeze([
  "canvas", "size", "theme", "visibility", "reducedMotion", "enabled", "stale", "convo",
  "runner", "geometry", "arrival", "spawnFx", "cancelSpawnFx", "pulse", "clear", "wake", "frame", "dispose",
] as const);

export const CONV_MOTION_OUTBOUND_TYPES = Object.freeze([
  "loop", "entryLanded", "entryRetired", "spawnFxPlanned", "spawnFxDone", "impactCount",
] as const);

export type ConvMotionTheme = "dark" | "light";
export type ConvMotionRunnerMode = "idle" | "thinking" | "sway";
export type ConvMotionLoopRate = "idle" | "slow" | "fast";

/** The 2D context the engine draws into (main-thread canvas or OffscreenCanvas). */
export type ConvMotionContext2D = CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D;

/**
 * Canvas backing-store surface. The engine only sizes it; the port that owns
 * the surface resolves its 2D context (an HTMLCanvasElement in local mode, an
 * OffscreenCanvas inside a worker).
 */
export interface ConvMotionSurface {
  width: number;
  height: number;
}

/** One in-flight entry stroke, measured by the adapter in canvas px. */
export interface ConvMotionEntryGeometry {
  id: number;
  /** The row left the document: the stroke retires on the next step. */
  gone: boolean;
  visible: boolean;
  left: number;
  width: number;
  x: number;
  y: number;
  /** A non-empty token/duration badge targets the landing. */
  badge: boolean;
  /** Trimmed badge text (a leading "+" becomes the floating popup). */
  label: string;
}

/** One spawn butterfly flock, measured by the adapter in canvas px. */
export interface ConvMotionSpawnGeometry {
  id: number;
  /** The spawning row left the document. */
  gone: boolean;
  /** False: no launch point on screen; only the #sbadge pulse carries it. */
  visible: boolean;
  /** Launch point (robot badges, row head, or the live spinner). */
  ax: number;
  ay: number;
  /** Raw #sbadge centre (the engine clamps it into the canvas). */
  tx: number;
  ty: number;
  badgeIn: boolean;
  /** Measured canvas box, floored at 20px. */
  bw: number;
  bh: number;
}

export type ConvMotionInbound =
  /** Attach a drawing surface. Ports substitute their own surface for null. */
  | { type: "canvas"; canvas: ConvMotionSurface | null; width: number; height: number; dpr: number }
  /** CSS-px canvas size and device pixel ratio (sent after every geometry read). */
  | { type: "size"; width: number; height: number; dpr: number }
  | { type: "theme"; theme: ConvMotionTheme }
  /** Document/surface visibility, including the activity-lease suspend. */
  | { type: "visibility"; visible: boolean }
  | { type: "reducedMotion"; reduced: boolean }
  | { type: "enabled"; enabled: boolean }
  | { type: "stale"; stale: boolean }
  /** Whether the conversation pane is shown (tabbed layouts, data-cv-off). */
  | { type: "convo"; shown: boolean }
  /** Live runner state; reset restarts the runner clock and trails. */
  | { type: "runner"; mode: ConvMotionRunnerMode; catId: string; reset: boolean; popIn: { cloudCondense: boolean } | null }
  | { type: "geometry"; anchorX: number; anchorY: number; anchorVisible: boolean; entries: ConvMotionEntryGeometry[]; spawnFx: ConvMotionSpawnGeometry[] }
  /** A fresh conversation row to paint (kind is its data-sumi tier). */
  | { type: "arrival"; id: number; kind: string; braid: boolean }
  | { type: "spawnFx"; id: number; count: number; hasTarget: boolean }
  | { type: "cancelSpawnFx" }
  /** Counter-only completion ring at the live spinner. */
  | { type: "pulse"; fail: boolean }
  /** Drop every transient particle and stop the loop. */
  | { type: "clear" }
  /** Start or stop the loop for the current state; urgent skips a pending slow-rate wait. */
  | { type: "wake"; urgent: boolean }
  /** Manual single step (tests and synchronous previews). */
  | { type: "frame"; dt: number }
  | { type: "dispose" };

export type ConvMotionOutbound =
  /** Loop transitions; rate is "fast" (per-frame) or "slow" (15 fps) while active. */
  | { type: "loop"; active: boolean; rate: ConvMotionLoopRate }
  /** A tool stroke landed on its badge: flash it. */
  | { type: "entryLanded"; id: number }
  /** A stroke finished or was discarded: release its DOM effects. */
  | { type: "entryRetired"; id: number }
  /** A spawn flock was planned; firstDur is the first swoop's flight time (s). */
  | { type: "spawnFxPlanned"; id: number; firstDur: number }
  | { type: "spawnFxDone"; id: number }
  /** Active rings in this generation. Starts at zero and reports changes only, including retirement. */
  | { type: "impactCount"; count: number };

export type ConvMotionInboundType = ConvMotionInbound["type"];
export type ConvMotionOutboundType = ConvMotionOutbound["type"];

/**
 * Main thread -> worker envelope. gen is the mount generation: each remount
 * transfers a new canvas under a higher gen, and the worker ignores messages
 * of older generations.
 */
export interface ConvMotionWorkerInbound {
  gen: number;
  msg: ConvMotionInbound;
}

/** Worker -> main thread envelope; replies carry the generation that produced them. */
export interface ConvMotionWorkerOutbound {
  gen: number;
  msg: ConvMotionOutbound;
}

/** The message port every engine host implements (local main thread or worker). */
export interface ConvMotionPort {
  post(msg: ConvMotionInbound): void;
  dispose(): void;
}
