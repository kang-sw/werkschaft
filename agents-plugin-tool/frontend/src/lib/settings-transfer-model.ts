export type TransferMode = "export" | "import";
export type TransferScope = "global" | "project";
export interface TransferSelection {
  scope: TransferScope;
  target: string;
  context: { worktree?: string; session?: string };
}
export interface TransferRow {
  id: string;
  scope: TransferScope;
  key: string;
  selectors?: Record<string, string>;
  value?: unknown;
  category: string;
  applicable: boolean;
  status: string;
  current?: unknown;
  warnings: string[];
}
export interface TransferDiagnostic { code: string; key?: string; scope?: TransferScope }
export interface TransferSnapshot {
  rows: TransferRow[];
  revision: string;
  diagnostics: TransferDiagnostic[];
}
export interface TransferApplyRequest extends TransferSelection {
  bundle: string;
  selection: string[];
  revision: string;
}

export const MAX_TRANSFER_ZIP_BYTES = 3 * 1024 * 1024;
export class TransferError extends Error {
  readonly code: string;
  constructor(code: string) { super(code); this.code = code; }
}

export function selectable(row: TransferRow): boolean {
  return row.applicable && ["stored", "changed", "unchanged"].includes(row.status);
}

const DIAGNOSTIC_KEYS: Readonly<Record<string, string>> = {
  stored: "js.settings.transfer.stored",
  changed: "js.settings.transfer.changed",
  unchanged: "js.settings.transfer.unchanged",
  excluded: "js.settings.transfer.excluded",
  unknown_key: "js.settings.transfer.unknown_key",
  unsafe_value: "js.settings.transfer.unsafe_value",
  invalid_value: "js.settings.transfer.invalid_value",
  companion_unavailable: "js.settings.transfer.companion_unavailable",
  global_only: "js.settings.transfer.global_only",
  project_bundle: "js.settings.transfer.project_bundle",
  bare_stripped: "js.settings.transfer.bare_stripped",
  missing_provider: "js.settings.transfer.missing_provider",
};
export function diagnosticKey(code: string): string {
  return Object.prototype.hasOwnProperty.call(DIAGNOSTIC_KEYS, code)
    ? DIAGNOSTIC_KEYS[code]!
    : "js.settings.transfer.skipped";
}

export function checkboxState(rows: readonly TransferRow[], selected: ReadonlySet<string>) {
  const eligible = rows.filter(selectable);
  const count = eligible.filter(row => selected.has(row.id)).length;
  return { checked: count > 0 && count === eligible.length, mixed: count > 0 && count < eligible.length, disabled: eligible.length === 0 };
}

function canonical(value: unknown): string {
  if (Array.isArray(value)) return "[" + value.map(canonical).join(",") + "]";
  if (value && typeof value === "object") {
    return "{" + Object.entries(value).sort(([a], [b]) => a.localeCompare(b))
      .map(([key, entry]) => JSON.stringify(key) + ":" + canonical(entry)).join(",") + "}";
  }
  return JSON.stringify(value) ?? "";
}

/** Memory only. Selection changes invalidate the revision, even when the target is unchanged. */
export class SettingsTransferModel {
  mode: TransferMode;
  target: TransferSelection;
  rows: TransferRow[] = [];
  diagnostics: TransferDiagnostic[] = [];
  selected = new Set<string>();
  revision = "";
  bundle = "";
  busy = false;
  private selections: Partial<Record<TransferMode, Set<string>>> = {};
  private readonly initialCategories?: ReadonlySet<string>;

  constructor(mode: TransferMode, selection: TransferSelection, categories?: readonly string[]) {
    this.mode = mode;
    this.target = structuredClone(selection);
    if (categories) this.initialCategories = new Set(categories);
  }

  setMode(mode: TransferMode): void {
    if (this.busy || mode === this.mode) return;
    this.mode = mode;
    this.rows = [];
    this.diagnostics = [];
    this.selected = new Set(this.selections[mode]);
    this.revision = "";
  }

  setTarget(selection: TransferSelection): void {
    if (this.busy || canonical(this.target) === canonical(selection)) return;
    this.target = structuredClone(selection);
    this.revision = "";
  }

  setBundle(bundle: string): void {
    if (this.busy) return;
    this.bundle = bundle;
    this.rows = [];
    this.diagnostics = [];
    delete this.selections.import;
    this.selected = new Set();
    this.revision = "";
  }

  install(snapshot: TransferSnapshot): void {
    this.rows = snapshot.rows;
    this.diagnostics = snapshot.diagnostics ?? [];
    const remembered = this.selections[this.mode];
    this.selected = new Set(this.rows.filter(row => selectable(row) && (
      remembered ? remembered.has(row.id) : !this.initialCategories || this.initialCategories.has(row.category)
    )).map(row => row.id));
    this.selections[this.mode] = this.selected;
    this.revision = this.mode === "import" ? snapshot.revision : "";
  }

  /** Returns exactly the changed leaves so the view can patch them and their ancestors. */
  check(ids: readonly string[], checked: boolean): string[] {
    if (this.busy) return [];
    const wanted = new Set(ids);
    const changed: string[] = [];
    for (const row of this.rows) {
      if (!wanted.has(row.id) || !selectable(row) || this.selected.has(row.id) === checked) continue;
      if (checked) this.selected.add(row.id);
      else this.selected.delete(row.id);
      changed.push(row.id);
    }
    if (changed.length) {
      this.revision = "";
      this.selections[this.mode] = this.selected;
    }
    return changed;
  }

  get conflictingSources(): boolean {
    if (this.mode !== "import") return false;
    const values = new Map<string, string>();
    for (const row of this.rows) {
      if (!this.selected.has(row.id)) continue;
      const identity = row.key + canonical(row.selectors ?? {});
      const value = canonical(row.value);
      if (values.has(identity) && values.get(identity) !== value) return true;
      values.set(identity, value);
    }
    return false;
  }

  get canApply(): boolean {
    return this.mode === "import" && !this.busy && !!this.bundle && !!this.revision &&
      this.selected.size > 0 && !this.conflictingSources;
  }

  captureApply(): TransferApplyRequest {
    if (!this.canApply) throw new TransferError("preview_required");
    return { ...structuredClone(this.target), bundle: this.bundle, selection: [...this.selected], revision: this.revision };
  }

  stale(): void { this.revision = ""; }
}

/** A successful write always calls the parent's both-scope refresh exactly once. */
export async function applySettingsTransfer(
  model: SettingsTransferModel,
  post: (request: TransferApplyRequest) => Promise<unknown>,
  onApplied: () => Promise<boolean>,
): Promise<"applied" | "draft_conflict"> {
  const request = model.captureApply();
  model.busy = true;
  try {
    await post(request);
    model.stale(); // A refresh failure must never turn into a second write.
    try {
      return await onApplied() ? "draft_conflict" : "applied";
    } catch {
      throw new TransferError("refresh_error");
    }
  } catch (error) {
    if (error instanceof TransferError && error.code === "stale_revision") model.stale();
    throw error;
  } finally {
    model.busy = false;
  }
}

export async function encodeTransferUpload(file: Pick<Blob, "size" | "arrayBuffer">): Promise<string> {
  if (file.size > MAX_TRANSFER_ZIP_BYTES) throw new TransferError("too_large");
  const bytes = new Uint8Array(await file.arrayBuffer());
  if (bytes.length > MAX_TRANSFER_ZIP_BYTES) throw new TransferError("too_large");
  let binary = "";
  for (let i = 0; i < bytes.length; i += 8192) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  }
  return btoa(binary);
}
