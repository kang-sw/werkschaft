import { validateClipV2 } from "./validate.ts";
import type { ClipV2Document } from "./validate.ts";
import { readLegacyClip } from "./legacy.ts";
import type { LegacyClip } from "./legacy.ts";

export type ClipSource = "v2" | "v1" | "std";
export type ReadClip = (source: ClipSource, ref: string) => string | undefined | Promise<string | undefined>;
export type ResolvedClip =
  | { source: "v2" | "std"; document: ClipV2Document; refs: readonly string[] }
  | { source: "v1"; document: LegacyClip; refs: readonly [] };

export interface ClipClosure {
  root: string;
  clips: ReadonlyMap<string, ResolvedClip>;
}

export async function loadClipClosure(root: string, read: ReadClip): Promise<ClipClosure> {
  const clips = new Map<string, ResolvedClip>();
  const active = new Set<string>();
  let instances = 0;

  async function resolve(ref: string): Promise<ResolvedClip> {
    try {
      const standard = ref.startsWith("std:");
      const current = await read(standard ? "std" : "v2", ref);
      if (current !== undefined) {
        return { source: standard ? "std" : "v2", ...validateClipV2(current, standard ? undefined : ref) };
      }
      if (!standard) {
        const legacy = await read("v1", ref);
        if (legacy !== undefined) return { source: "v1", document: readLegacyClip(legacy, ref), refs: [] };
      }
      throw new Error(standard ? "unknown std clip" : "missing local clip");
    } catch (error) {
      throw new Error(`${ref}: ${error instanceof Error ? error.message : String(error)}`, { cause: error });
    }
  }

  async function walk(ref: string, depth: number): Promise<void> {
    if (active.has(ref)) throw new Error(`blend cycle at ${ref}`);
    if (depth > 4) throw new Error(`blend depth exceeds 4 at ${ref}`);
    if (depth > 0 && ++instances > 32) throw new Error("blend closure exceeds 32 expanded instances");
    let clip = clips.get(ref);
    if (!clip) {
      clip = await resolve(ref);
      clips.set(ref, clip);
    }
    active.add(ref);
    for (const child of clip.refs) await walk(child, depth + 1);
    active.delete(ref);
  }

  await walk(root, 0);
  return { root, clips };
}
