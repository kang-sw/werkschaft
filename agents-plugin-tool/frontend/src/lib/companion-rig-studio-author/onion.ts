import type { StudioBridge } from "./bridge.ts";
import type { StudioAsset } from "./asset.ts";
import type { CaptureHumanoid, CaptureVector } from "./quad-capture.ts";
import { selectTraceBones } from "./skeletal-trace.ts";

interface OnionAttribute { array: Float32Array; needsUpdate: boolean }
interface OnionGeometry { setAttribute(name: string, attribute: OnionAttribute): void; dispose(): void }
interface OnionMaterial { opacity: number; color: { set(value: string): void }; dispose(): void }
interface OnionLine {
  geometry: OnionGeometry; material: OnionMaterial; frustumCulled: boolean;
  name: string;
}
export interface OnionHost {
  THREE: {
    Vector3: new () => CaptureVector;
    BufferGeometry: new () => OnionGeometry;
    Float32BufferAttribute: new (array: Float32Array, size: number) => OnionAttribute;
    LineBasicMaterial: new (options: { color: string; transparent: boolean; opacity: number; depthWrite: boolean; depthTest: boolean }) => OnionMaterial;
    LineSegments: new (geometry: OnionGeometry, material: OnionMaterial) => OnionLine;
  };
  root: {
    visible: boolean; add(line: OnionLine): void; remove(line: OnionLine): void;
    addEventListener(type: "onion-reset", fn: () => void): void;
    removeEventListener(type: "onion-reset", fn: () => void): void;
  };
  humanoid?: CaptureHumanoid;
  requestRender(): void;
}
export interface OnionNeighbor { time: number; side: "previous" | "next"; distance: number }
export const ONION_COLORS = { previous: "#7dd3fc", next: "#fbbf24" } as const;

export function planOnionTimes(time: number, duration: number, count: 1 | 2, stride: 1 | 3 | 6, snapFps: number): OnionNeighbor[] {
  if (!Number.isFinite(time) || !Number.isFinite(duration) || duration <= 0) return [];
  const fps = snapFps || 30, t = Math.max(0, Math.min(duration, time)), seen = new Set([t]);
  const result: OnionNeighbor[] = [];
  for (let k = 1; k <= count; k++) for (const sign of [-1, 1]) {
    const neighbor = Math.max(0, Math.min(duration, t + sign * k * stride / fps));
    if (seen.has(neighbor)) continue;
    seen.add(neighbor);
    result.push({ time: neighbor, side: sign < 0 ? "previous" : "next", distance: k });
  }
  return result;
}

/** Neighbor evaluation never seeks the workspace or pauses playback. Restore even a failed apply. */
export function sampleOnion(S: StudioBridge, host: OnionHost, asset: StudioAsset, neighbors: readonly OnionNeighbor[]) {
  const humanoid = host.humanoid;
  if (!humanoid || !S.stage?.applyClipV2) throw new Error("Onion rig unavailable");
  const selection = selectTraceBones(name => !!humanoid.getNormalizedBoneNode(name), "key");
  if (!selection.edges.length) throw new Error("Onion skeleton unavailable");
  const selectedBone = S.stage.getSelectedAuthorBone?.(), vector = new host.THREE.Vector3();
  try {
    return neighbors.map(neighbor => {
      S.stage!.applyClipV2!(asset, neighbor.time, 0);
      const positions = new Float32Array(selection.edges.length * 6);
      let i = 0;
      for (const edge of selection.edges) for (const name of edge) {
        const point = humanoid.getNormalizedBoneNode(name)!.getWorldPosition(vector);
        positions[i++] = point.x; positions[i++] = point.y; positions[i++] = point.z;
      }
      return { ...neighbor, positions };
    });
  } finally {
    try { S.evaluateCurrentPose(); }
    finally {
      // Match capture restoration: selecting null clears cue attachment, so pose() runs last.
      try { if (selectedBone !== undefined) S.stage?.selectAuthorBone?.(selectedBone); }
      finally { S.author?.pose(); }
    }
  }
}
export interface OnionFrame {
  asset: StudioAsset | null | undefined;
  time: number; duration: number; count: 1 | 2; stride: 1 | 3 | 6; fps: number;
  playing: boolean; simulator: boolean; capturing: boolean; hidden?: boolean;
}
type Ghost = { line: OnionLine; attribute: OnionAttribute };
/** No scheduler: callers send existing timeline/status events. Playback is bounded to 4 batches/s. */
export function createOnion(S: StudioBridge, now: () => number = () => performance.now()) {
  let enabled = false, failed = false, lastAsset: StudioAsset | null | undefined;
  let lastHost: OnionHost | undefined, key = "", sampledAt = -Infinity, disposed = false;
  const ghosts: Ghost[] = [];
  function remove(ghost: Ghost) {
    lastHost?.root.remove(ghost.line);
    ghost.line.geometry.dispose(); ghost.line.material.dispose();
  }
  function clear() {
    const changed = ghosts.length > 0;
    for (const ghost of ghosts) remove(ghost);
    ghosts.length = 0; key = "";
    if (changed) lastHost?.requestRender();
  }
  function resetHost() {
    clear(); lastHost?.root.removeEventListener("onion-reset", resetHost);
    lastHost = undefined; lastAsset = undefined;
  }
  function update(frame: OnionFrame) {
    if (disposed) return;
    const host = S.stage?.getOnionHost?.();
    if (lastAsset !== frame.asset || host?.root !== lastHost?.root || host?.humanoid !== lastHost?.humanoid) {
      clear(); lastHost?.root.removeEventListener("onion-reset", resetHost);
      lastAsset = frame.asset; lastHost = host; failed = false;
      lastHost?.root.addEventListener("onion-reset", resetHost);
    }
    const available = !!frame.asset && !!host?.humanoid && !!S.stage?.applyClipV2;
    if (!enabled || !available || frame.simulator || frame.capturing || frame.hidden) { clear(); return; }
    const nextKey = [Math.round(frame.time * (frame.fps || 30)), frame.duration, frame.count, frame.stride, frame.fps].join(":");
    if (key === nextKey || (frame.playing && now() - sampledAt < 250)) return;
    try {
      // A zero-delta seek canonically settles springs, like ordinary scrubbing.
      // With onion ON during playback this trades secondary-motion history for
      // deterministic ghosts, at most four times per second; the live loop continues.
      const samples = sampleOnion(S, host!, frame.asset!, planOnionTimes(frame.time, frame.duration, frame.count, frame.stride, frame.fps));
      for (let i = 0; i < samples.length; i++) {
        const sample = samples[i]!;
        let ghost = ghosts[i];
        if (ghost && ghost.attribute.array.length !== sample.positions.length) {
          remove(ghost); ghosts.splice(i, 1); ghost = undefined;
        }
        if (!ghost) {
          const THREE = host!.THREE, geometry = new THREE.BufferGeometry();
          const attribute = new THREE.Float32BufferAttribute(sample.positions, 3);
          geometry.setAttribute("position", attribute);
          const material = new THREE.LineBasicMaterial({ color: ONION_COLORS[sample.side], transparent: true,
            opacity: .62, depthWrite: false, depthTest: false });
          const line = new THREE.LineSegments(geometry, material);
          line.frustumCulled = false; host!.root.add(line);
          ghost = { line, attribute }; ghosts.splice(i, 0, ghost);
        } else {
          ghost.attribute.array.set(sample.positions); ghost.attribute.needsUpdate = true;
        }
        ghost.line.name = "onion-" + sample.side;
        ghost.line.material.color.set(ONION_COLORS[sample.side]);
        ghost.line.material.opacity = sample.distance === 1 ? .62 : .34;
      }
      while (ghosts.length > samples.length) remove(ghosts.pop()!);
      key = nextKey; sampledAt = now(); failed = false;
      host!.requestRender();
    } catch {
      clear(); enabled = false; failed = true;
    }
  }
  return {
    update, enabled: () => enabled, failed: () => failed,
    setEnabled(on: boolean) { enabled = on; failed = false; if (!on) clear(); },
    dispose() { resetHost(); enabled = false; disposed = true; },
  };
}
