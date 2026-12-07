export type SnapFps = 0 | 30 | 60;

export function isSnapFps(v: unknown): v is SnapFps {
  return v === 0 || v === 30 || v === 60;
}

function clampTime(tS: number, totalS: number): number {
  return Math.max(0, Math.min(totalS, tS));
}

/** Free movement only: authored-time navigation must bypass this function. */
export function snapTime(tS: number, fps: SnapFps, totalS: number): number {
  return clampTime(fps ? Math.round(tS * fps) / fps : tS, totalS);
}

export function frameIndex(tS: number, fps: SnapFps): number {
  return Math.round(tS * (fps || 30));
}

export function stepFrame(tS: number, delta: number, fps: SnapFps, totalS: number): number {
  return clampTime(Math.round(frameIndex(tS, fps) + delta) / (fps || 30), totalS);
}
