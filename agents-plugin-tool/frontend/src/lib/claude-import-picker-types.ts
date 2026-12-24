import type {
  ClaudeImportJobResponse,
  ClaudeImportJobStep,
  ClaudeImportOpenDetail,
  ClaudeImportPreviewResponse,
  ClaudeImportSessionItem,
  ClaudeImportSourceSelection,
  TranslateFn,
} from "./claude-import-picker-model.ts";

export type ModalView = "picker" | "progress" | "done";
export type PreviewStatus = "idle" | "loading" | "loaded" | "error";

export interface PickerState {
  open: boolean;
  view: ModalView;
  detail: ClaudeImportOpenDetail | null;
  query: string;
  page: number;
  total: number;
  sourceDirs: string[];
  searchTruncated: boolean;
  items: ClaudeImportSessionItem[];
  listLoading: boolean;
  listLoadedOnce: boolean;
  listError: string;
  selection: ClaudeImportSourceSelection | null;
  manualOpen: boolean;
  manualError: string;
  previewStatus: PreviewStatus;
  previewData: ClaudeImportPreviewResponse | null;
  previewError: string;
  postPending: boolean;
  postError: string;
  job: ClaudeImportJobResponse | null;
  cancelPending: boolean;
  cancelConflict: boolean;
  jobPollError: string;
}

export const MOUNTED_FLAG = "__wsClaudeImportPickerMounted";

export const STEP_I18N_KEY: Record<ClaudeImportJobStep, string> = {
  preprocess: "js.claude_import.step_preprocess",
  summarize: "js.claude_import.step_summarize",
  create_session: "js.claude_import.step_create_session",
  done: "js.claude_import.step_done",
};

export function makeTranslator(doc: Document): TranslateFn {
  return (key: string, ...args: Array<string | number>): string => {
    const win = doc.defaultView as (Window & { wsT?: TranslateFn }) | null;
    if (win && typeof win.wsT === "function") {
      return win.wsT(key, ...args);
    }
    return args.reduce<string>(
      (acc, arg, idx) => acc.replace(`{${idx}}`, String(arg)),
      key,
    );
  };
}

export function el<K extends keyof HTMLElementTagNameMap>(
  doc: Document,
  tag: K,
  className?: string | null,
  text?: string,
): HTMLElementTagNameMap[K] {
  const node = doc.createElement(tag);
  if (className) {
    node.className = className;
  }
  if (text !== undefined) {
    node.textContent = text;
  }
  return node;
}

export function clearNode(node: HTMLElement): void {
  while (node.firstChild) {
    node.removeChild(node.firstChild);
  }
}

export function isAbortError(err: unknown): boolean {
  return Boolean(
    err &&
      typeof err === "object" &&
      "name" in err &&
      (err as { name?: unknown }).name === "AbortError",
  );
}

export function isFocusable(node: HTMLElement): boolean {
  if (node.hidden) {
    return false;
  }
  const maybeDisabled = node as HTMLButtonElement;
  if (maybeDisabled.disabled) {
    return false;
  }
  const tabIndex = node.getAttribute("tabindex");
  if (tabIndex === "-1") {
    return false;
  }
  return true;
}
