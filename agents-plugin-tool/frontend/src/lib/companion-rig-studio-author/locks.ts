import { validateClipV2, type ClipV2Document } from "../companion-clip-v2/validate.ts";
import { isRecord } from "./ast.ts";
import { insertKeyframe, readKeyframes, timelineTime, type Keyframe } from "./timeline-ops.ts";

export interface LockStorage { getItem(key: string): string | null; setItem(key: string, value: string): void }
export interface KeyframeIdentity { readonly id: string; readonly atS: number; readonly locked: boolean }
export interface KeyframeRetime { readonly fromS: number; readonly toS: number }
export interface KeyframeDrift { readonly id: string; readonly atS: number; readonly reason: "changed" | "missing" }
interface Entry { id: string; atS: number; snapshot?: unknown[][] }

export class LockedKeyframeError extends Error {
  readonly keyIds: readonly string[];
  constructor(keyIds: readonly string[]) {
    super("Locked keyframe cannot be changed");
    this.name = "LockedKeyframeError";
    this.keyIds = Object.freeze([...keyIds]);
  }
}

export interface KeyframeLocks {
  sync(document: ClipV2Document, retimes?: readonly KeyframeRetime[]): readonly KeyframeIdentity[];
  list(): readonly KeyframeIdentity[];
  setLocked(document: ClipV2Document, id: string, locked: boolean): void;
  isLocked(id: string): boolean;
  guard(before: ClipV2Document, after: ClipV2Document): void;
  detectDrift(document: ClipV2Document): readonly KeyframeDrift[];
  restore(document: ClipV2Document, id: string): ClipV2Document;
}

export function keyframeLockStorageKey(packId: string, clipKey: string): string {
  return "ws.rig-studio.keyframes.v1:" + JSON.stringify([packId, clipKey]);
}

// Property order changes in AI-authored JSON are not pose/channel drift.
function canonical(value: unknown): string {
  if (Array.isArray(value)) return "[" + value.map(canonical).join(",") + "]";
  if (isRecord(value)) return "{" + Object.keys(value).sort().map(key => JSON.stringify(key) + ":" + canonical(value[key])).join(",") + "}";
  return JSON.stringify(value) ?? "null";
}
function same(a: unknown, b: unknown): boolean { return canonical(a) === canonical(b); }
function browserStorage(): LockStorage | undefined {
  try { return typeof sessionStorage === "undefined" ? undefined : sessionStorage; } catch { return undefined; }
}
function frameAt(frames: readonly Keyframe[], atS: number): Keyframe | undefined {
  return frames.find(frame => frame.atS === atS);
}

/** Authoring session sidecar, not a history manager. Wrap mutations/restoration in history.runTx. */
export function createKeyframeLocks(packId: string, clipKey: string, storage: LockStorage | undefined = browserStorage()): KeyframeLocks {
  const storageKey = keyframeLockStorageKey(packId, clipKey);
  let entries: Entry[] = [];
  let sequence = 0;
  function checkDocument(document: ClipV2Document): void {
    if (document.schema !== "ws-companion-clip/v2" || document.key !== clipKey) throw new Error("Lock store belongs to another clip");
  }
  try {
    const raw = storage?.getItem(storageKey);
    if (raw) {
      const state: unknown = JSON.parse(raw);
      if (!isRecord(state) || state.version !== 1 || !Array.isArray(state.entries) || state.entries.length > 4096 ||
        !Number.isSafeInteger(state.sequence) || (state.sequence as number) < 0) throw new Error("Invalid lock state");
      const ids = new Set<string>();
      const times = new Set<number>();
      entries = state.entries.map((value: unknown) => {
        if (!isRecord(value) || typeof value.id !== "string" || !/^key_[1-9][0-9]*$/.test(value.id) ||
          typeof value.atS !== "number" || ids.has(value.id) || times.has(value.atS)) throw new Error("Invalid keyframe identity");
        timelineTime(value.atS);
        ids.add(value.id);
        times.add(value.atS);
        const entry: Entry = { id: value.id, atS: value.atS };
        if (value.snapshot !== undefined) {
          if (!Array.isArray(value.snapshot)) throw new Error("Invalid keyframe snapshot");
          const snapshot = value.snapshot as unknown[][];
          // Reuse the real grammar to reject corrupted storage and embedded non-v2 keys.
          validateClipV2(JSON.stringify({ schema: "ws-companion-clip/v2", key: clipKey, dur: 600, steps: [["at", value.atS], ...snapshot] }));
          if (snapshot.some(step => step[0] === "at")) throw new Error("Snapshot contains timestamps");
          entry.snapshot = structuredClone(snapshot);
        }
        return entry;
      });
      sequence = Math.max(state.sequence as number, ...entries.map(entry => Number(entry.id.slice(4))));
      if (!Number.isSafeInteger(sequence) || sequence >= Number.MAX_SAFE_INTEGER) throw new Error("Invalid keyframe sequence");
    }
  } catch {
    entries = [];
    sequence = 0;
  }

  let lastSaved = canonical({ version: 1, sequence, entries });
  function persist(): void {
    const value = canonical({ version: 1, sequence, entries });
    if (value === lastSaved) return;
    try { storage?.setItem(storageKey, value); lastSaved = value; } catch { /* A denied/quota-full store keeps the in-memory session usable. */ }
  }
  function list(): readonly KeyframeIdentity[] {
    return entries.map(entry => ({ id: entry.id, atS: entry.atS, locked: entry.snapshot !== undefined })).sort((a, b) => a.atS - b.atS);
  }
  function entryFor(id: string): Entry {
    const entry = entries.find(entry => entry.id === id);
    if (!entry) throw new Error("Unknown keyframe ID");
    return entry;
  }
  function sync(document: ClipV2Document, retimes: readonly KeyframeRetime[] = []): readonly KeyframeIdentity[] {
    checkDocument(document);
    const frames = readKeyframes(document);
    const moved = new Map<string, number>();
    const fromTimes = new Set<number>();
    const toTimes = new Set<number>();
    for (const { fromS, toS } of retimes) {
      timelineTime(fromS); timelineTime(toS);
      const entry = entries.find(entry => entry.atS === fromS);
      if (!entry || !frameAt(frames, toS) || fromTimes.has(fromS) || toTimes.has(toS)) throw new Error("Invalid keyframe retime mapping");
      if (entry.snapshot !== undefined && fromS !== toS) throw new LockedKeyframeError([entry.id]);
      fromTimes.add(fromS); toTimes.add(toS);
      moved.set(entry.id, toS);
    }
    const next = entries.map(entry => ({ ...entry, atS: moved.get(entry.id) ?? entry.atS }))
      .filter(entry => entry.snapshot !== undefined || frameAt(frames, entry.atS));
    if (new Set(next.map(entry => entry.atS)).size !== next.length) throw new Error("Keyframe retime destination is occupied");
    for (const frame of frames) {
      if (!next.some(entry => entry.atS === frame.atS)) {
        if (sequence >= Number.MAX_SAFE_INTEGER - 1) throw new Error("Keyframe ID limit exceeded");
        next.push({ id: "key_" + (++sequence), atS: frame.atS });
      }
    }
    entries = next;
    persist();
    return list();
  }
  function setLocked(document: ClipV2Document, id: string, locked: boolean): void {
    checkDocument(document);
    const entry = entryFor(id);
    if (locked) {
      if (entry.snapshot !== undefined) return; // Never replace an anchor with drifted AI bytes.
      const frame = frameAt(readKeyframes(document), entry.atS);
      if (!frame) throw new Error("Cannot lock a missing keyframe");
      entry.snapshot = frame.steps.map(step => structuredClone([...step]));
    } else delete entry.snapshot;
    persist();
  }
  function detectDrift(document: ClipV2Document): readonly KeyframeDrift[] {
    checkDocument(document);
    const frames = readKeyframes(document);
    return entries.flatMap<KeyframeDrift>(entry => {
      if (entry.snapshot === undefined) return [];
      const frame = frameAt(frames, entry.atS);
      return !frame ? [{ id: entry.id, atS: entry.atS, reason: "missing" as const }]
        : !same(frame.steps, entry.snapshot) ? [{ id: entry.id, atS: entry.atS, reason: "changed" as const }] : [];
    });
  }
  function guard(before: ClipV2Document, after: ClipV2Document): void {
    checkDocument(before); checkDocument(after);
    const previous = readKeyframes(before), next = readKeyframes(after);
    const blocked = entries.filter(entry => entry.snapshot !== undefined &&
      !same(frameAt(previous, entry.atS)?.steps, frameAt(next, entry.atS)?.steps)).map(entry => entry.id);
    if (blocked.length) throw new LockedKeyframeError(blocked);
  }
  function restore(document: ClipV2Document, id: string): ClipV2Document {
    checkDocument(document);
    const entry = entryFor(id);
    if (entry.snapshot === undefined) throw new Error("Keyframe is not locked");
    // Replace only this timestamp; validate the completed replacement atomically.
    const base = { ...document, steps: readKeyframes(document).filter(frame => frame.atS !== entry.atS)
      .flatMap(frame => [["at", frame.atS], ...frame.steps.map(step => [...step])]) };
    return insertKeyframe(base, entry.atS, entry.snapshot);
  }
  return { sync, list, setLocked, isLocked: id => entryFor(id).snapshot !== undefined, guard, detectDrift, restore };
}
