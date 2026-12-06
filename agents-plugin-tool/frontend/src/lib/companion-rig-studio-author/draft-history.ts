function clone<T>(value: T): T {
  return value === null || value === undefined ? value : structuredClone(value);
}

function canonical(value: unknown): string {
  if (value === null || value === undefined) return "null";
  return JSON.stringify(value, (_key, node: unknown) => {
    if (!node || typeof node !== "object" || Array.isArray(node)) return node;
    return Object.fromEntries(Object.entries(node).sort(([a], [b]) => a.localeCompare(b)));
  }) ?? "null";
}

interface DraftHistoryEntry<T> {
  readonly before: T | null;
  readonly after: T | null;
}

export interface DraftHistoryOptions {
  readonly maxEntries?: number;
}

export interface DraftHistoryDebugState {
  readonly undoCount: number;
  readonly redoCount: number;
  readonly grouping: boolean;
  readonly groupDepth: number;
}

export type DraftHistoryStep<T> =
  | { readonly applied: true; readonly state: T | null }
  | { readonly applied: false };

export interface DraftHistory<T> {
  record(before: T | null, after: T | null): boolean;
  begin(current: T | null): void;
  end(current: T | null): boolean;
  isActive(): boolean;
  canUndo(): boolean;
  canRedo(): boolean;
  peekUndo(): DraftHistoryStep<T>;
  peekRedo(): DraftHistoryStep<T>;
  undo(): DraftHistoryStep<T>;
  redo(): DraftHistoryStep<T>;
  clear(): void;
  getDebugState(): DraftHistoryDebugState;
}

/** Bounded undo/redo stack for uncommitted draft overlays with re-entrant begin/end grouping. */
export function createDraftHistory<T>(options: DraftHistoryOptions = {}): DraftHistory<T> {
  const rawMax = options.maxEntries ?? 100;
  const maxEntries = Number.isInteger(rawMax) && rawMax > 0 ? rawMax : 100;
  const undoStack: DraftHistoryEntry<T>[] = [];
  const redoStack: DraftHistoryEntry<T>[] = [];
  let groupDepth = 0;
  let groupBaseline: T | null = null;

  function push(before: T | null, after: T | null): boolean {
    if (canonical(before) === canonical(after)) return false;
    undoStack.push({ before: clone(before), after: clone(after) });
    if (undoStack.length > maxEntries) undoStack.splice(0, undoStack.length - maxEntries);
    redoStack.length = 0;
    return true;
  }

  return {
    record(before, after) {
      if (groupDepth > 0) return false;
      return push(before, after);
    },
    begin(current) {
      if (groupDepth === 0) groupBaseline = clone(current);
      groupDepth++;
    },
    end(current) {
      if (groupDepth === 0) return false;
      groupDepth--;
      if (groupDepth > 0) return false;
      const start = groupBaseline;
      groupBaseline = null;
      return push(start, current);
    },
    isActive: () => groupDepth > 0,
    canUndo: () => groupDepth === 0 && undoStack.length > 0,
    canRedo: () => groupDepth === 0 && redoStack.length > 0,
    peekUndo() {
      if (groupDepth > 0 || !undoStack.length) return { applied: false };
      return { applied: true, state: clone(undoStack.at(-1)!.before) };
    },
    peekRedo() {
      if (groupDepth > 0 || !redoStack.length) return { applied: false };
      return { applied: true, state: clone(redoStack.at(-1)!.after) };
    },
    undo() {
      if (groupDepth > 0 || !undoStack.length) return { applied: false };
      const entry = undoStack.pop()!;
      redoStack.push(entry);
      return { applied: true, state: clone(entry.before) };
    },
    redo() {
      if (groupDepth > 0 || !redoStack.length) return { applied: false };
      const entry = redoStack.pop()!;
      undoStack.push(entry);
      return { applied: true, state: clone(entry.after) };
    },
    clear() {
      undoStack.length = 0;
      redoStack.length = 0;
      groupDepth = 0;
      groupBaseline = null;
    },
    getDebugState() {
      return {
        undoCount: undoStack.length,
        redoCount: redoStack.length,
        grouping: groupDepth > 0,
        groupDepth,
      };
    },
  };
}
