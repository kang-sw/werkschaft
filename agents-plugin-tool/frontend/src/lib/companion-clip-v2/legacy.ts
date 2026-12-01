export interface LegacyKeyframe {
  t: number;
  ease?: string;
  easing?: string;
  [key: string]: unknown;
}

export interface LegacyClip {
  schema: "ws-companion-clip/v1";
  key: string;
  duration_s: number;
  loop?: boolean;
  ease?: string;
  easing?: string;
  keyframes: LegacyKeyframe[];
  [key: string]: unknown;
}

export function readLegacyClip(raw: string, key: string): LegacyClip {
  if (new TextEncoder().encode(raw).length > 256 * 1024) throw new Error("clip exceeds the 256 KiB limit");
  const clip = JSON.parse(raw) as Partial<LegacyClip> | null;
  if (clip?.schema !== "ws-companion-clip/v1" || clip.key !== key) throw new Error("invalid legacy clip schema or key");
  const duration = clip.duration_s;
  if (typeof duration !== "number" || !Number.isFinite(duration) || duration < 0.1 || duration > 30) {
    throw new Error("duration_s must be between 0.1 and 30");
  }
  const frames = clip.keyframes;
  if (!Array.isArray(frames) || frames.length < 1 || frames.length > 32) {
    throw new Error("keyframes must hold 1 to 32 entries");
  }
  let previous = -1;
  for (const frame of frames) {
    if (!Number.isFinite(frame?.t) || frame.t < 0 || frame.t > duration || frame.t <= previous) {
      throw new Error("keyframe t must be strictly ascending and within [0, duration_s]");
    }
    previous = frame.t;
  }
  return clip as LegacyClip;
}
