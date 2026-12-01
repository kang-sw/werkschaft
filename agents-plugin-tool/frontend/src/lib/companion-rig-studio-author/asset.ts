import type * as Engine from "../../companion-clip-v2.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";
export interface StudioAsset {
  engine: typeof Engine;
  document: ClipV2Document;
  program: ReturnType<typeof Engine.compileClosure>;
  duration: number;
  loop: boolean | readonly [number, number] | null;
  raw?: string;
}
/** Cached closure is compile context, never editable state. Always replace asset identity. */
export function recompileStudioAsset(asset: StudioAsset, document: ClipV2Document): StudioAsset {
  const checked = asset.engine.validateClipV2(JSON.stringify(document), document.key);
  const closure = asset.program.closure;
  const clips = new Map(closure.clips);
  clips.set(closure.root, { source: "v2", ...checked });
  const program = asset.engine.compileClosure({ ...closure, clips });
  const info = asset.engine.createPlayback(program).info;
  return { ...asset, document: checked.document, program, raw: JSON.stringify(checked.document),
    duration: info.duration / 1000, loop: info.loop };
}
