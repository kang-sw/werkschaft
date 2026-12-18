// Readonly typed bridge to the per-document overlay-yield signal.
//
// The dashboard's classic scenery manager installs exactly one signal per
// owning document as `window.wsOverlayYield`. It is seeded before consumers
// subscribe and publishes the combined DOM/shell overlay state through
// `current()` and `subscribe()`. Consumers without a signal stay ungated.

export interface OverlayYieldSignal {
  /** Current combined overlay state (DOM overlays plus shell state). */
  current(): boolean;
  /** Subscribes and delivers the current state synchronously; returns cleanup. */
  subscribe(listener: (yielded: boolean) => void): () => void;
}

type OverlayYieldHost = { wsOverlayYield?: OverlayYieldSignal | null } | null | undefined;

/** The overlay-yield signal installed in `win`'s document, or null when absent. */
export function overlayYieldFor(win: OverlayYieldHost | Window): OverlayYieldSignal | null {
  let raw: OverlayYieldSignal | null | undefined;
  try {
    raw = (win as OverlayYieldHost)?.wsOverlayYield;
  } catch {
    return null; // cross-origin window access throws
  }
  if (!raw || typeof raw.current !== "function" || typeof raw.subscribe !== "function") return null;
  const g = raw;
  return {
    current: () => g.current(),
    subscribe: listener => g.subscribe(listener),
  };
}
