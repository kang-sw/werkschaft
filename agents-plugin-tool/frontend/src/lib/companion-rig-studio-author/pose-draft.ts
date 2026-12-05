import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

export type PoseDraftValue = string | number | boolean | null;
export interface PoseDraftDelta {
  /** JSON-pointer path, capped at 256 characters. Deltas are summaries, not patches. */
  path: string;
  before?: PoseDraftValue;
  after?: PoseDraftValue;
}
export interface PoseDraftState {
  dirty: boolean;
  auto_key: boolean;
  draft_at_s: number | null;
  /** First 64 leaf differences; strings capped at 128 characters. */
  deltas: PoseDraftDelta[];
}
export interface PoseDraftOptions {
  getDocument(): ClipV2Document | null;
  /** The integrator owns cue insertion, deduplication, history and saving. */
  commit(document: ClipV2Document, atS: number): boolean;
  preview(document: ClipV2Document | null): void;
  /** Called only when an external reload discards a dirty draft. */
  notice?(reason: string): void;
}

const clone = <T>(value: T): T => structuredClone(value);
function canonical(value: unknown): string {
  return JSON.stringify(value, (_key, node: unknown) => {
    if (!node || typeof node !== "object" || Array.isArray(node)) return node;
    return Object.fromEntries(Object.entries(node).sort(([a], [b]) => a.localeCompare(b)));
  });
}
function differences(before: unknown, after: unknown): PoseDraftDelta[] {
  const result: PoseDraftDelta[] = [];
  const scalar = (value: unknown): PoseDraftValue | undefined => {
    if (typeof value === "string") return value.slice(0, 128);
    if (value === null || typeof value === "boolean") return value;
    if (typeof value === "number" && Number.isFinite(value)) return value;
    return undefined;
  };
  function walk(a: unknown, b: unknown, path: string): void {
    if (result.length >= 64 || canonical(a) === canonical(b)) return;
    if (path.length < 256 && ((a !== null && typeof a === "object") || (b !== null && typeof b === "object"))) {
      const left = a !== null && typeof a === "object" ? a as Record<string, unknown> : {};
      const right = b !== null && typeof b === "object" ? b as Record<string, unknown> : {};
      for (const key of [...new Set([...Object.keys(left), ...Object.keys(right)])].sort()) {
        walk(left[key], right[key], path + "/" + key.replace(/~/g, "~0").replace(/\//g, "~1"));
        if (result.length >= 64) break;
      }
    } else {
      result.push({ path: path.slice(0, 256), before: scalar(a), after: scalar(b) });
    }
  }
  walk(before, after, "");
  return result;
}

/** An in-memory document overlay. No clip mutation, history stack, timers or I/O. */
export function createPoseDraft(options: PoseDraftOptions) {
  let base: ClipV2Document | null = null;
  let overlay: ClipV2Document | null = null;
  let anchor: number | null = null;
  let autoKey = false;
  let pack: string | undefined, clip: string | undefined;
  const dirty = () => overlay !== null && base !== null && canonical(overlay) !== canonical(base);
  function clear(): void {
    base = overlay = null; anchor = null;
    options.preview(null);
  }
  function discard(reason: string): void {
    if (!overlay) return;
    const notify = dirty() && (reason === "external" || reason === "reload" || reason === "external-reload");
    clear();
    if (notify) options.notice?.(reason);
  }
  function commit(): boolean {
    if (!overlay || anchor === null || !dirty()) return false;
    if (!options.commit(clone(overlay), anchor)) return false;
    clear();
    return true;
  }
  return {
    edit(document: ClipV2Document, atS: number): boolean {
      if (!Number.isFinite(atS) || atS < 0 || atS > 600) return false;
      if (anchor !== null && anchor !== atS) discard("time");
      if (!base) {
        const current = options.getDocument();
        if (!current) return false;
        base = clone(current); anchor = atS;
      }
      overlay = clone(document);
      if (!dirty()) { clear(); return false; }
      options.preview(clone(overlay));
      return autoKey ? commit() : true;
    },
    commit,
    discard,
    time(atS: number, playing: boolean): void {
      if (overlay && (playing || atS !== anchor)) discard(playing ? "playback" : "time");
    },
    selection(nextPack: string, nextClip: string): void {
      if (pack !== nextPack || clip !== nextClip) discard("selection");
      pack = nextPack; clip = nextClip;
    },
    getDraftPoseState(): PoseDraftState {
      return { dirty: dirty(), auto_key: autoKey, draft_at_s: anchor, deltas: overlay && base ? differences(base, overlay) : [] };
    },
    getOverlayDocument(): ClipV2Document | null { return overlay ? clone(overlay) : null; },
    setAutoKey(on: boolean): void { autoKey = on; },
  };
}
