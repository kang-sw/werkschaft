import {
  buildJobRequestBody,
  buildJobSteps,
  buildPreviewQuery,
  buildSessionsQuery,
  buildTargetSummary,
  CLAUDE_IMPORT_DEBOUNCE_MS,
  CLAUDE_IMPORT_LARGE_BYTES,
  CLAUDE_IMPORT_OPEN_EVENT,
  CLAUDE_IMPORT_PAGE_SIZE,
  CLAUDE_IMPORT_POLL_INTERVAL_MS,
  computeTotalPages,
  createDebouncer,
  extractSessionIdPrefix,
  formatByteSize,
  formatRelativeTime,
  isJobTerminal,
  parseApiError,
  validateManualSource,
  type ClaudeImportJobResponse,
  type ClaudeImportJobStep,
  type ClaudeImportListResponse,
  type ClaudeImportOpenDetail,
  type ClaudeImportPreviewResponse,
  type ClaudeImportSessionItem,
  type ClaudeImportSourceSelection,
  type TimerLike,
  type TranslateFn,
} from "./claude-import-picker-model.ts";

export { CLAUDE_IMPORT_OPEN_EVENT };

export interface ClaudeImportMountOptions {
  fetch?: typeof fetch;
  timers?: TimerLike;
  now?: () => number;
  navigate?: (url: string) => void;
  debounceMs?: number;
  pollIntervalMs?: number;
}

export interface ClaudeImportPickerHandle {
  open(detail: ClaudeImportOpenDetail): void;
  close(): void;
  destroy(): void;
}

type ModalView = "picker" | "progress" | "done";
type PreviewStatus = "idle" | "loading" | "loaded" | "error";

interface PickerState {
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

const MOUNTED_FLAG = "__wsClaudeImportPickerMounted";

const STEP_I18N_KEY: Record<ClaudeImportJobStep, string> = {
  preprocess: "js.claude_import.step_preprocess",
  summarize: "js.claude_import.step_summarize",
  create_session: "js.claude_import.step_create_session",
  done: "js.claude_import.step_done",
};

function makeTranslator(doc: Document): TranslateFn {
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

function el<K extends keyof HTMLElementTagNameMap>(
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

function clearNode(node: HTMLElement): void {
  while (node.firstChild) {
    node.removeChild(node.firstChild);
  }
}

function isAbortError(err: unknown): boolean {
  return Boolean(
    err &&
      typeof err === "object" &&
      "name" in err &&
      (err as { name?: unknown }).name === "AbortError",
  );
}

function isFocusable(node: HTMLElement): boolean {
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

export function mount(
  doc: Document = document,
  options: ClaudeImportMountOptions = {},
): ClaudeImportPickerHandle {
  const docRecord = doc as unknown as Record<string, unknown>;
  if (docRecord[MOUNTED_FLAG] && !options.fetch && !options.timers) {
    const existing = docRecord[MOUNTED_FLAG] as ClaudeImportPickerHandle;
    return existing;
  }

  const t = makeTranslator(doc);
  const fetchFn: typeof fetch =
    options.fetch ??
    ((input, init) => {
      const win = doc.defaultView;
      if (win && typeof win.fetch === "function") {
        return win.fetch(input, init);
      }
      return globalThis.fetch(input, init);
    });
  const timers: TimerLike = options.timers ?? {
    setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
    clearTimeout: (id) => globalThis.clearTimeout(id as ReturnType<typeof setTimeout>),
  };
  const nowFn = options.now ?? (() => Date.now());
  const navigateFn =
    options.navigate ??
    ((url: string) => {
      const win = doc.defaultView;
      if (win && win.location && typeof win.location.assign === "function") {
        win.location.assign(url);
      }
    });
  const debounceMs = options.debounceMs ?? CLAUDE_IMPORT_DEBOUNCE_MS;
  const pollIntervalMs = options.pollIntervalMs ?? CLAUDE_IMPORT_POLL_INTERVAL_MS;

  const state: PickerState = {
    open: false,
    view: "picker",
    detail: null,
    query: "",
    page: 1,
    total: 0,
    sourceDirs: [],
    searchTruncated: false,
    items: [],
    listLoading: false,
    listLoadedOnce: false,
    listError: "",
    selection: null,
    manualOpen: false,
    manualError: "",
    previewStatus: "idle",
    previewData: null,
    previewError: "",
    postPending: false,
    postError: "",
    job: null,
    cancelPending: false,
    cancelConflict: false,
    jobPollError: "",
  };

  let previousFocus: HTMLElement | null = null;
  let listAbort: AbortController | null = null;
  let previewAbort: AbortController | null = null;
  let pollAbort: AbortController | null = null;
  let pollTimer: unknown = null;
  let pollScheduled = false;
  let listSeq = 0;
  let previewSeq = 0;
  let pollSeq = 0;
  let submissionSeq = 0;
  let pollStopped = false;
  let pollDelayMs = pollIntervalMs;
  let renderedSteps = "";

  const searchDebouncer = createDebouncer(debounceMs, timers);

  // Build dialog DOM once and append to body.
  const scrim = el(doc, "div", "ci-scrim");
  scrim.hidden = true;
  scrim.setAttribute("data-testid", "claude-import-scrim");

  const dialog = el(doc, "div", "ci-modal");
  dialog.setAttribute("role", "dialog");
  dialog.setAttribute("aria-modal", "true");
  dialog.setAttribute("aria-labelledby", "ci-modal-title");
  dialog.setAttribute("data-testid", "claude-import-modal");
  dialog.setAttribute("data-claude-import-modal", "1");
  scrim.appendChild(dialog);

  // Header
  const header = el(doc, "header", "ci-hd");
  const headerTop = el(doc, "div", "ci-hd-top");
  const titleEl = el(doc, "h2", "ci-title", t("js.claude_import.title"));
  titleEl.id = "ci-modal-title";
  const closeBtn = el(doc, "button", "ci-close", "×");
  closeBtn.type = "button";
  closeBtn.setAttribute("aria-label", t("js.claude_import.close"));
  closeBtn.setAttribute("data-testid", "claude-import-close");
  headerTop.appendChild(titleEl);
  headerTop.appendChild(closeBtn);
  header.appendChild(headerTop);

  const headerMeta = el(doc, "div", "ci-hd-meta");
  const workspaceWrap = el(doc, "div", "ci-ws");
  workspaceWrap.appendChild(el(doc, "span", "ci-ws-lbl", t("js.claude_import.workspace_label")));
  const workspaceCode = el(doc, "code", "ci-ws-code");
  workspaceCode.setAttribute("data-testid", "claude-import-workspace");
  workspaceWrap.appendChild(workspaceCode);

  const sourceMeta = el(doc, "div", "ci-src-meta");
  const sourceDirsEl = el(doc, "span", "ci-src-dirs");
  sourceDirsEl.setAttribute("data-testid", "claude-import-sources");
  const manualToggleBtn = el(doc, "button", "ci-manual-toggle", t("js.claude_import.manual_toggle"));
  manualToggleBtn.type = "button";
  manualToggleBtn.setAttribute("aria-expanded", "false");
  manualToggleBtn.setAttribute("data-testid", "claude-import-manual-toggle");
  sourceMeta.appendChild(sourceDirsEl);
  sourceMeta.appendChild(manualToggleBtn);

  headerMeta.appendChild(workspaceWrap);
  headerMeta.appendChild(sourceMeta);
  header.appendChild(headerMeta);

  // Manual fallback disclosure panel
  const manualPanel = el(doc, "section", "ci-manual-panel");
  manualPanel.hidden = true;
  manualPanel.setAttribute("data-testid", "claude-import-manual-panel");
  const manualHint = el(doc, "p", "ci-manual-hint", t("js.claude_import.manual_hint"));
  const manualRow = el(doc, "div", "ci-manual-row");
  const manualInput = el(doc, "input", "ci-manual-input");
  manualInput.type = "text";
  manualInput.autocomplete = "off";
  manualInput.spellcheck = false;
  manualInput.placeholder = t("js.claude_import.manual_placeholder");
  manualInput.setAttribute("aria-label", t("js.claude_import.manual_toggle"));
  manualInput.setAttribute("data-testid", "claude-import-manual-input");
  const manualApplyBtn = el(doc, "button", "ci-btn ci-btn-tonal", t("js.claude_import.manual_apply"));
  manualApplyBtn.type = "button";
  manualApplyBtn.setAttribute("data-testid", "claude-import-manual-apply");
  const manualClearBtn = el(doc, "button", "ci-btn ci-btn-ghost", t("js.claude_import.manual_clear"));
  manualClearBtn.type = "button";
  manualClearBtn.hidden = true;
  manualClearBtn.setAttribute("data-testid", "claude-import-manual-clear");
  manualRow.appendChild(manualInput);
  manualRow.appendChild(manualApplyBtn);
  manualRow.appendChild(manualClearBtn);

  const manualActiveEl = el(doc, "p", "ci-manual-active");
  manualActiveEl.hidden = true;
  manualActiveEl.setAttribute("data-testid", "claude-import-manual-active");
  const manualErrorEl = el(doc, "p", "ci-inline-err");
  manualErrorEl.hidden = true;
  manualErrorEl.setAttribute("role", "alert");
  manualErrorEl.setAttribute("data-testid", "claude-import-manual-error");

  manualPanel.appendChild(manualHint);
  manualPanel.appendChild(manualRow);
  manualPanel.appendChild(manualActiveEl);
  manualPanel.appendChild(manualErrorEl);
  header.appendChild(manualPanel);
  dialog.appendChild(header);

  // View 1: Picker split view
  const pickerView = el(doc, "div", "ci-view ci-view-picker");
  pickerView.setAttribute("data-testid", "claude-import-picker-view");

  const toolbar = el(doc, "div", "ci-toolbar");
  const searchWrap = el(doc, "label", "ci-search-wrap");
  const searchIco = el(doc, "span", "ci-search-ico");
  searchIco.setAttribute("aria-hidden", "true");
  const searchInput = el(doc, "input", "ci-search");
  searchInput.type = "search";
  searchInput.autocomplete = "off";
  searchInput.spellcheck = false;
  searchInput.placeholder = t("js.claude_import.search_placeholder");
  searchInput.setAttribute("aria-label", t("js.claude_import.search_aria"));
  searchInput.setAttribute("data-testid", "claude-import-search");
  searchWrap.appendChild(searchIco);
  searchWrap.appendChild(searchInput);
  const matchCountEl = el(doc, "span", "ci-match-count");
  matchCountEl.setAttribute("data-testid", "claude-import-match-count");
  toolbar.appendChild(searchWrap);
  toolbar.appendChild(matchCountEl);
  pickerView.appendChild(toolbar);

  const split = el(doc, "div", "ci-split");
  const listCol = el(doc, "div", "ci-list-col");
  const listEl = el(doc, "div", "ci-list");
  listEl.setAttribute("role", "listbox");
  listEl.setAttribute("aria-label", t("js.claude_import.title"));
  listEl.setAttribute("data-testid", "claude-import-list");
  listCol.appendChild(listEl);

  const pager = el(doc, "div", "ci-pager");
  pager.setAttribute("data-testid", "claude-import-pager");
  const prevBtn = el(doc, "button", "ci-btn ci-btn-ghost ci-pager-btn", t("js.claude_import.pager_prev"));
  prevBtn.type = "button";
  prevBtn.setAttribute("data-testid", "claude-import-pager-prev");
  const pagerInfoEl = el(doc, "span", "ci-pager-info");
  pagerInfoEl.setAttribute("data-testid", "claude-import-pager-info");
  const nextBtn = el(doc, "button", "ci-btn ci-btn-ghost ci-pager-btn", t("js.claude_import.pager_next"));
  nextBtn.type = "button";
  nextBtn.setAttribute("data-testid", "claude-import-pager-next");
  pager.appendChild(prevBtn);
  pager.appendChild(pagerInfoEl);
  pager.appendChild(nextBtn);
  listCol.appendChild(pager);

  const previewCol = el(doc, "aside", "ci-preview-col");
  previewCol.setAttribute("data-testid", "claude-import-preview");
  const previewHeader = el(doc, "div", "ci-preview-hd");
  previewHeader.appendChild(el(doc, "span", "ci-preview-title", t("js.claude_import.preview_title")));
  const previewMetaEl = el(doc, "span", "ci-preview-meta");
  previewHeader.appendChild(previewMetaEl);
  previewCol.appendChild(previewHeader);
  const previewBody = el(doc, "div", "ci-preview-body");
  previewBody.setAttribute("data-testid", "claude-import-preview-body");
  previewCol.appendChild(previewBody);

  split.appendChild(listCol);
  split.appendChild(previewCol);
  pickerView.appendChild(split);

  const postErrorEl = el(doc, "div", "ci-banner-err");
  postErrorEl.hidden = true;
  postErrorEl.setAttribute("role", "alert");
  postErrorEl.setAttribute("data-testid", "claude-import-post-error");
  pickerView.appendChild(postErrorEl);

  const pickerFooter = el(doc, "footer", "ci-ft");
  const targetBadge = el(doc, "div", "ci-target");
  targetBadge.setAttribute("data-testid", "claude-import-target");
  const targetPrefix = el(doc, "span", "ci-target-lbl", t("js.claude_import.target_prefix"));
  const targetVal = el(doc, "span", "ci-target-val");
  targetBadge.appendChild(targetPrefix);
  targetBadge.appendChild(targetVal);

  const footerActions = el(doc, "div", "ci-ft-actions");
  const cancelBtn = el(doc, "button", "ci-btn ci-btn-ghost", t("js.claude_import.cancel"));
  cancelBtn.type = "button";
  cancelBtn.setAttribute("data-testid", "claude-import-cancel");
  const importBtn = el(doc, "button", "ci-btn ci-btn-primary", t("js.claude_import.import_cta"));
  importBtn.type = "button";
  importBtn.disabled = true;
  importBtn.setAttribute("data-testid", "claude-import-submit");
  footerActions.appendChild(cancelBtn);
  footerActions.appendChild(importBtn);

  pickerFooter.appendChild(targetBadge);
  pickerFooter.appendChild(footerActions);
  pickerView.appendChild(pickerFooter);
  dialog.appendChild(pickerView);

  // View 2: Progress view
  const progressView = el(doc, "div", "ci-view ci-view-progress");
  progressView.hidden = true;
  progressView.setAttribute("data-testid", "claude-import-progress-view");

  const progressTitle = el(doc, "h3", "ci-sub-title", t("js.claude_import.progress_title"));
  const progressBarTrack = el(doc, "div", "ci-bar-track");
  progressBarTrack.setAttribute("role", "progressbar");
  progressBarTrack.setAttribute("aria-valuemin", "0");
  progressBarTrack.setAttribute("aria-valuemax", "100");
  progressBarTrack.setAttribute("aria-valuenow", "0");
  progressBarTrack.setAttribute("data-testid", "claude-import-progress-bar");
  const progressBarFill = el(doc, "div", "ci-bar-fill");
  progressBarTrack.appendChild(progressBarFill);

  const stepListEl = el(doc, "ol", "ci-steps");
  stepListEl.setAttribute("data-testid", "claude-import-steps");

  const cancelNoticeEl = el(doc, "p", "ci-banner-warn");
  cancelNoticeEl.hidden = true;
  cancelNoticeEl.setAttribute("role", "status");
  cancelNoticeEl.setAttribute("data-testid", "claude-import-cancel-notice");

  const jobErrorEl = el(doc, "div", "ci-banner-err");
  jobErrorEl.hidden = true;
  jobErrorEl.setAttribute("role", "alert");
  jobErrorEl.setAttribute("data-testid", "claude-import-job-error");

  const progressFooter = el(doc, "footer", "ci-ft");
  const progressActions = el(doc, "div", "ci-ft-actions ci-ft-actions-end");
  const progressBackBtn = el(doc, "button", "ci-btn ci-btn-ghost", t("js.claude_import.back_to_list"));
  progressBackBtn.type = "button";
  progressBackBtn.hidden = true;
  progressBackBtn.setAttribute("data-testid", "claude-import-back");
  const jobRetryBtn = el(doc, "button", "ci-btn ci-btn-primary", t("js.claude_import.retry"));
  jobRetryBtn.type = "button";
  jobRetryBtn.hidden = true;
  jobRetryBtn.setAttribute("data-testid", "claude-import-job-retry");
  const jobCancelBtn = el(doc, "button", "ci-btn ci-btn-tonal", t("js.claude_import.cancel_job"));
  jobCancelBtn.type = "button";
  jobCancelBtn.setAttribute("data-testid", "claude-import-job-cancel");
  progressActions.appendChild(progressBackBtn);
  progressActions.appendChild(jobRetryBtn);
  progressActions.appendChild(jobCancelBtn);
  progressFooter.appendChild(progressActions);

  progressView.appendChild(progressTitle);
  progressView.appendChild(stepListEl);
  progressView.appendChild(progressBarTrack);
  progressView.appendChild(cancelNoticeEl);
  progressView.appendChild(jobErrorEl);
  progressView.appendChild(progressFooter);
  dialog.appendChild(progressView);

  // View 3: Completion view
  const doneView = el(doc, "div", "ci-view ci-view-done");
  doneView.hidden = true;
  doneView.setAttribute("data-testid", "claude-import-done-view");

  const doneHead = el(doc, "div", "ci-done-hd");
  doneHead.appendChild(el(doc, "h3", "ci-sub-title ci-done-title", t("js.claude_import.done_title")));
  doneHead.appendChild(el(doc, "p", "ci-done-sub", t("js.claude_import.done_subtitle")));
  doneView.appendChild(doneHead);

  const summaryBox = el(doc, "div", "ci-summary");
  summaryBox.setAttribute("data-testid", "claude-import-summary");
  doneView.appendChild(summaryBox);

  const snapshotsBox = el(doc, "div", "ci-snapshots");
  snapshotsBox.setAttribute("data-testid", "claude-import-snapshots");
  doneView.appendChild(snapshotsBox);

  const doneFooter = el(doc, "footer", "ci-ft");
  const doneTargetBadge = el(doc, "div", "ci-target");
  const doneTargetPrefix = el(doc, "span", "ci-target-lbl", t("js.claude_import.target_prefix"));
  const doneTargetVal = el(doc, "span", "ci-target-val");
  doneTargetBadge.appendChild(doneTargetPrefix);
  doneTargetBadge.appendChild(doneTargetVal);
  const doneActions = el(doc, "div", "ci-ft-actions");
  const reviewBtn = el(doc, "button", "ci-btn ci-btn-ghost", t("js.claude_import.review_btn"));
  reviewBtn.type = "button";
  reviewBtn.setAttribute("data-testid", "claude-import-review-btn");
  const openSessionBtn = el(doc, "button", "ci-btn ci-btn-primary", t("js.claude_import.open_session"));
  openSessionBtn.type = "button";
  openSessionBtn.setAttribute("data-testid", "claude-import-open-session-btn");
  doneActions.appendChild(reviewBtn);
  doneActions.appendChild(openSessionBtn);
  doneFooter.appendChild(doneTargetBadge);
  doneFooter.appendChild(doneActions);
  doneView.appendChild(doneFooter);
  dialog.appendChild(doneView);

  doc.body.appendChild(scrim);

  function clearPollTimer(): void {
    if (pollScheduled) {
      timers.clearTimeout(pollTimer);
      pollScheduled = false;
      pollTimer = null;
    }
  }

  function abortInFlight(): void {
    submissionSeq++;
    pollSeq++;
    searchDebouncer.cancel();
    clearPollTimer();
    if (listAbort) {
      listAbort.abort();
      listAbort = null;
    }
    if (previewAbort) {
      previewAbort.abort();
      previewAbort = null;
    }
    if (pollAbort) {
      pollAbort.abort();
      pollAbort = null;
    }
  }

  function setManualOpen(open: boolean): void {
    state.manualOpen = open;
    manualPanel.hidden = !open;
    manualToggleBtn.setAttribute("aria-expanded", String(open));
  }

  function renderHeader(): void {
    const root = state.detail?.root ?? "";
    workspaceCode.textContent = root;
    workspaceCode.title = root;

    if (!state.listLoadedOnce && state.listLoading) {
      sourceDirsEl.textContent = t("js.claude_import.loading_list");
    } else if (state.sourceDirs.length === 0) {
      sourceDirsEl.textContent = t("js.claude_import.source_none");
    } else if (state.sourceDirs.length === 1) {
      sourceDirsEl.textContent = t("js.claude_import.source_dirs", state.sourceDirs[0] ?? "");
    } else {
      sourceDirsEl.textContent = t(
        "js.claude_import.source_dirs_multi",
        state.sourceDirs[0] ?? "",
        state.sourceDirs.length - 1,
      );
    }

    const showManualActive =
      state.selection &&
      (state.selection.kind === "manual_path" || state.selection.kind === "manual_id");
    manualClearBtn.hidden = !showManualActive;
    if (showManualActive && state.selection) {
      const label =
        state.selection.kind === "manual_path"
          ? state.selection.file_path
          : state.selection.session_id;
      manualActiveEl.textContent = t("js.claude_import.manual_active", label);
      manualActiveEl.hidden = false;
    } else {
      manualActiveEl.textContent = "";
      manualActiveEl.hidden = true;
    }

    manualErrorEl.textContent = state.manualError;
    manualErrorEl.hidden = !state.manualError;

    const showPickerControls = state.view === "picker";
    manualToggleBtn.hidden = !showPickerControls;
    manualPanel.hidden = !showPickerControls || !state.manualOpen;
  }

  function renderList(): void {
    clearNode(listEl);
    const totalPages = computeTotalPages(state.total, CLAUDE_IMPORT_PAGE_SIZE);
    matchCountEl.textContent = state.searchTruncated
      ? t("js.claude_import.match_count_truncated", state.total)
      : t("js.claude_import.match_count", state.total);

    if (state.listLoading) {
      const loading = el(doc, "div", "ci-state", t("js.claude_import.loading_list"));
      loading.setAttribute("data-testid", "claude-import-list-loading");
      listEl.appendChild(loading);
    } else if (state.listError) {
      const box = el(doc, "div", "ci-state ci-state-err");
      box.setAttribute("data-testid", "claude-import-list-error");
      box.appendChild(el(doc, "p", null, t("js.claude_import.list_error", state.listError)));
      const retry = el(doc, "button", "ci-btn ci-btn-tonal", t("js.claude_import.retry"));
      retry.type = "button";
      retry.addEventListener("click", () => {
        void loadSessions();
      });
      box.appendChild(retry);
      listEl.appendChild(box);
    } else if (state.items.length === 0) {
      const empty = el(doc, "div", "ci-state ci-empty");
      empty.setAttribute("data-testid", "claude-import-empty");
      const emptyIco = el(doc, "span", "ci-empty-icon");
      emptyIco.setAttribute("aria-hidden", "true");
      empty.appendChild(emptyIco);
      empty.appendChild(el(doc, "p", "ci-empty-title", t("js.claude_import.empty_title")));
      empty.appendChild(el(doc, "p", "ci-empty-desc", t("js.claude_import.empty_desc")));
      listEl.appendChild(empty);
    } else {
      const nowMs = nowFn();
      const selectedPath = state.selection?.kind === "list" ? state.selection.file_path : "";
      for (const item of state.items) {
        const isSelected = selectedPath === item.file_path;
        const row = el(doc, "button", isSelected ? "ci-row is-selected" : "ci-row");
        row.type = "button";
        row.setAttribute("role", "option");
        row.setAttribute("aria-selected", String(isSelected));
        row.setAttribute("data-testid", "claude-import-row");
        row.setAttribute("data-session-id", item.session_id);

        const promptText = String(item.first_prompt ?? "").trim();
        const promptEl = el(
          doc,
          "div",
          promptText ? "ci-row-prompt" : "ci-row-prompt ci-prompt-empty",
          promptText || t("js.claude_import.prompt_empty"),
        );
        row.appendChild(promptEl);

        const meta = el(doc, "div", "ci-row-meta");
        const rel = formatRelativeTime(item.updated_at, nowMs, t);
        if (rel) {
          meta.appendChild(el(doc, "span", "ci-meta-time", rel));
        }
        meta.appendChild(el(doc, "span", "ci-meta-size", formatByteSize(item.size_bytes)));
        meta.appendChild(el(doc, "code", "ci-meta-id", extractSessionIdPrefix(item.session_id)));
        if (item.large_transcript || item.size_bytes > CLAUDE_IMPORT_LARGE_BYTES) {
          const badge = el(doc, "span", "ci-large-badge", t("js.claude_import.large_badge"));
          badge.setAttribute("data-testid", "claude-import-large-badge");
          meta.appendChild(badge);
        }
        row.appendChild(meta);

        row.addEventListener("click", () => {
          selectListItem(item);
        });
        listEl.appendChild(row);
      }
    }

    const isEmptyNoPreview =
      !state.listLoading && !state.listError && state.items.length === 0 && !state.selection;
    split.className = isEmptyNoPreview ? "ci-split is-empty" : "ci-split";
    pager.hidden = !state.listLoading && state.items.length === 0;

    pagerInfoEl.textContent = t("js.claude_import.pager_info", state.page, totalPages);
    prevBtn.disabled = state.listLoading || state.page <= 1;
    nextBtn.disabled = state.listLoading || state.page >= totalPages;
  }

  function renderPreview(): void {
    clearNode(previewBody);
    previewMetaEl.textContent = "";

    if (state.previewStatus === "idle") {
      const idle = el(doc, "div", "ci-preview-state", t("js.claude_import.preview_idle"));
      idle.setAttribute("data-testid", "claude-import-preview-idle");
      previewBody.appendChild(idle);
      return;
    }

    if (state.previewStatus === "loading") {
      const loading = el(doc, "div", "ci-preview-state ci-preview-loading", t("js.claude_import.preview_loading"));
      loading.setAttribute("data-testid", "claude-import-preview-loading");
      previewBody.appendChild(loading);
      return;
    }

    if (state.previewStatus === "error") {
      const errBox = el(doc, "div", "ci-preview-state ci-state-err");
      errBox.setAttribute("data-testid", "claude-import-preview-error");
      errBox.appendChild(el(doc, "p", null, t("js.claude_import.preview_error", state.previewError)));
      const retry = el(doc, "button", "ci-btn ci-btn-tonal", t("js.claude_import.retry"));
      retry.type = "button";
      retry.addEventListener("click", () => {
        if (state.selection) {
          void loadPreview(state.selection);
        }
      });
      errBox.appendChild(retry);
      previewBody.appendChild(errBox);
      return;
    }

    const data = state.previewData;
    if (!data) {
      return;
    }
    const metaParts = [extractSessionIdPrefix(data.session_id), formatByteSize(data.size_bytes)].filter(Boolean);
    previewMetaEl.textContent = metaParts.join(" · ");

    if (!data.turns || data.turns.length === 0) {
      const empty = el(doc, "div", "ci-preview-state", t("js.claude_import.preview_empty"));
      empty.setAttribute("data-testid", "claude-import-preview-empty");
      previewBody.appendChild(empty);
    } else {
      const turnsWrap = el(doc, "div", "ci-turns");
      turnsWrap.setAttribute("data-testid", "claude-import-preview-turns");
      for (const turn of data.turns) {
        const isUser = turn.role === "user";
        const card = el(doc, "article", isUser ? "ci-turn ci-turn-user" : "ci-turn ci-turn-assistant");
        card.setAttribute("data-role", turn.role);
        const roleLabel = isUser
          ? t("js.claude_import.role_user")
          : t("js.claude_import.role_assistant");
        card.appendChild(el(doc, "div", "ci-turn-role", roleLabel));
        card.appendChild(el(doc, "div", "ci-turn-text", turn.text));
        turnsWrap.appendChild(card);
      }
      previewBody.appendChild(turnsWrap);
    }

    if (data.truncated_head) {
      const notice = el(doc, "div", "ci-preview-trunc", t("js.claude_import.preview_truncated"));
      notice.setAttribute("data-testid", "claude-import-preview-truncated");
      previewBody.appendChild(notice);
    }
  }

  function renderPickerFooter(): void {
    const summary = state.detail
      ? buildTargetSummary(state.detail.launch, state.detail.targetLabel)
      : "";
    targetVal.textContent = summary;

    postErrorEl.textContent = state.postError;
    postErrorEl.hidden = !state.postError;

    importBtn.disabled = !state.selection || state.postPending;
    importBtn.textContent = state.postPending
      ? t("js.claude_import.importing")
      : t("js.claude_import.import_cta");
  }

  function renderProgress(): void {
    const { steps, progressPct } = buildJobSteps(
      pollStopped && state.job ? { ...state.job, status: "failed" } : state.job,
    );
    progressBarTrack.setAttribute("aria-valuenow", String(progressPct));
    progressBarFill.style.width = `${progressPct}%`;

    const stepKey = steps.map((step) => step.state).join(",");
    if (stepKey !== renderedSteps) {
      renderedSteps = stepKey;
      clearNode(stepListEl);
      for (const step of steps) {
        const li = el(doc, "li", `ci-step ci-step-${step.state}`);
        li.setAttribute("data-testid", "claude-import-step");
        li.setAttribute("data-step", step.key);
        li.setAttribute("data-state", step.state);
        li.appendChild(el(doc, "span", "ci-step-dot"));
        li.appendChild(el(doc, "span", "ci-step-label", t(STEP_I18N_KEY[step.key])));
        stepListEl.appendChild(li);
      }
    }

    cancelNoticeEl.textContent = state.cancelConflict ? t("js.claude_import.cancel_conflict") : "";
    cancelNoticeEl.hidden = !state.cancelConflict;

    const status = state.job?.status ?? "running";
    const terminalError =
      status === "failed"
        ? state.job?.error || t("js.claude_import.job_failed")
        : status === "cancelled"
          ? t("js.claude_import.job_cancelled")
          : state.jobPollError;
    jobErrorEl.textContent = terminalError;
    jobErrorEl.hidden = !terminalError;

    const failedOrCancelled = status === "failed" || status === "cancelled";
    const nonCancellableStep =
      state.job?.step === "create_session" || state.job?.step === "done";

    progressBackBtn.hidden = !failedOrCancelled && !pollStopped;
    jobRetryBtn.hidden = !failedOrCancelled;
    jobCancelBtn.hidden = failedOrCancelled || pollStopped;
    jobCancelBtn.disabled = state.cancelPending || state.cancelConflict || nonCancellableStep;
    jobCancelBtn.textContent = state.cancelPending
      ? t("js.claude_import.cancelling")
      : t("js.claude_import.cancel_job");
  }

  function appendSummaryTextSection(labelKey: string, text: string | undefined): void {
    const clean = String(text ?? "").trim();
    if (!clean) {
      return;
    }
    const sec = el(doc, "section", "ci-sum-sec");
    sec.appendChild(el(doc, "h4", "ci-sum-hd", t(labelKey)));
    sec.appendChild(el(doc, "p", "ci-sum-body", clean));
    summaryBox.appendChild(sec);
  }

  function appendSummaryListSection(labelKey: string, items: string[] | undefined): void {
    const filtered = (items ?? []).map((x) => String(x).trim()).filter(Boolean);
    if (filtered.length === 0) {
      return;
    }
    const sec = el(doc, "section", "ci-sum-sec");
    sec.appendChild(el(doc, "h4", "ci-sum-hd", t(labelKey)));
    const ul = el(doc, "ul", "ci-sum-list");
    for (const entry of filtered) {
      ul.appendChild(el(doc, "li", null, entry));
    }
    sec.appendChild(ul);
    summaryBox.appendChild(sec);
  }

  function renderDone(): void {
    clearNode(summaryBox);
    clearNode(snapshotsBox);

    const summary = state.job?.summary_preview;
    if (summary) {
      appendSummaryTextSection("js.claude_import.summary_goal", summary.goal_and_context);
      appendSummaryTextSection("js.claude_import.summary_current", summary.current_work);
      appendSummaryListSection("js.claude_import.summary_decisions", summary.decisions);
      appendSummaryListSection("js.claude_import.summary_files", summary.files_and_artifacts);
      appendSummaryListSection("js.claude_import.summary_next", summary.open_questions_or_next_steps);
      appendSummaryListSection("js.claude_import.summary_caveats", summary.caveats);
    }
    summaryBox.hidden = summaryBox.childNodes.length === 0;

    const snapshots = (state.job?.snapshot_paths ?? []).map((p) => String(p).trim()).filter(Boolean);
    if (snapshots.length > 0) {
      snapshotsBox.hidden = false;
      snapshotsBox.appendChild(el(doc, "h4", "ci-sum-hd", t("js.claude_import.snapshots_title")));
      const ul = el(doc, "ul", "ci-snap-list");
      for (const snap of snapshots) {
        const li = el(doc, "li");
        li.appendChild(el(doc, "code", "ci-snap-path", snap));
        ul.appendChild(li);
      }
      snapshotsBox.appendChild(ul);
    } else {
      snapshotsBox.hidden = true;
    }

    doneTargetVal.textContent = state.detail
      ? buildTargetSummary(state.detail.launch, state.detail.targetLabel)
      : "";
    openSessionBtn.disabled = !state.job?.session_url;
  }

  function renderAll(): void {
    pickerView.hidden = state.view !== "picker";
    progressView.hidden = state.view !== "progress";
    doneView.hidden = state.view !== "done";
    renderHeader();
    if (state.view === "picker") {
      renderList();
      renderPreview();
      renderPickerFooter();
    } else if (state.view === "progress") {
      renderProgress();
    } else {
      renderDone();
    }
  }

  async function loadSessions(): Promise<void> {
    if (!state.open || !state.detail) {
      return;
    }
    if (listAbort) {
      listAbort.abort();
    }
    const ctrl = new AbortController();
    listAbort = ctrl;
    const seq = ++listSeq;
    state.listLoading = true;
    state.listError = "";
    renderHeader();
    renderList();

    const url = buildSessionsQuery(state.detail.root, state.query, state.page, CLAUDE_IMPORT_PAGE_SIZE);
    try {
      const resp = await fetchFn(url, {
        method: "GET",
        credentials: "same-origin",
        signal: ctrl.signal,
      });
      const text = await resp.text();
      if (!state.open || seq !== listSeq) {
        return;
      }
      if (!resp.ok) {
        state.listLoading = false;
        state.listLoadedOnce = true;
        state.listError = parseApiError(resp.status, text, t("js.claude_import.list_error", resp.status));
        renderHeader();
        renderList();
        return;
      }
      const data = JSON.parse(text) as ClaudeImportListResponse;
      state.listLoading = false;
      state.listLoadedOnce = true;
      state.sourceDirs = Array.isArray(data.source_dirs) ? data.source_dirs : [];
      state.total = typeof data.total === "number" ? data.total : 0;
      state.page = typeof data.page === "number" && data.page >= 1 ? data.page : state.page;
      state.searchTruncated = Boolean(data.search_truncated);
      state.items = Array.isArray(data.items) ? data.items : [];
      if (state.items.length === 0) {
        setManualOpen(true);
      }
      renderHeader();
      renderList();
    } catch (err) {
      if (isAbortError(err) || !state.open || seq !== listSeq) {
        return;
      }
      state.listLoading = false;
      state.listLoadedOnce = true;
      state.listError = err instanceof Error ? err.message : String(err);
      renderHeader();
      renderList();
    }
  }

  async function loadPreview(selection: ClaudeImportSourceSelection): Promise<void> {
    if (!state.open || !state.detail) {
      return;
    }
    if (previewAbort) {
      previewAbort.abort();
    }
    const ctrl = new AbortController();
    previewAbort = ctrl;
    const seq = ++previewSeq;
    state.previewStatus = "loading";
    state.previewData = null;
    state.previewError = "";
    renderPreview();

    const url = buildPreviewQuery(selection, state.detail.root);
    try {
      const resp = await fetchFn(url, {
        method: "GET",
        credentials: "same-origin",
        signal: ctrl.signal,
      });
      const text = await resp.text();
      if (!state.open || seq !== previewSeq) {
        return;
      }
      if (!resp.ok) {
        state.previewStatus = "error";
        state.previewError = parseApiError(resp.status, text, `HTTP ${resp.status}`);
        renderPreview();
        return;
      }
      state.previewData = JSON.parse(text) as ClaudeImportPreviewResponse;
      state.previewStatus = "loaded";
      renderPreview();
    } catch (err) {
      if (isAbortError(err) || !state.open || seq !== previewSeq) {
        return;
      }
      state.previewStatus = "error";
      state.previewError = err instanceof Error ? err.message : String(err);
      renderPreview();
    }
  }

  function selectListItem(item: ClaudeImportSessionItem): void {
    state.postError = "";
    state.manualError = "";
    state.selection = {
      kind: "list",
      session_id: item.session_id,
      file_path: item.file_path,
      item,
    };
    renderHeader();
    renderList();
    renderPickerFooter();
    void loadPreview(state.selection);
  }

  function applyManualInput(): void {
    const raw = manualInput.value;
    const result = validateManualSource(raw);
    if (!result.ok) {
      state.manualError =
        result.reason === "empty"
          ? t("js.claude_import.manual_err_empty")
          : t("js.claude_import.manual_err_invalid");
      renderHeader();
      return;
    }
    state.manualError = "";
    state.postError = "";
    state.selection =
      result.kind === "file_path"
        ? { kind: "manual_path", file_path: result.file_path, raw }
        : { kind: "manual_id", session_id: result.session_id, raw };
    renderHeader();
    renderList();
    renderPickerFooter();
    void loadPreview(state.selection);
  }

  function clearManualSelection(): void {
    manualInput.value = "";
    state.manualError = "";
    if (state.selection && state.selection.kind !== "list") {
      state.selection = null;
      state.previewStatus = "idle";
      state.previewData = null;
      state.previewError = "";
      if (previewAbort) {
        previewAbort.abort();
        previewAbort = null;
      }
    }
    renderHeader();
    renderPreview();
    renderPickerFooter();
  }

  function scheduleNextPoll(): void {
    clearPollTimer();
    if (!state.open || pollStopped || state.view !== "progress" || !state.job || isJobTerminal(state.job.status)) {
      return;
    }
    if (doc.hidden) {
      return;
    }
    pollScheduled = true;
    pollTimer = timers.setTimeout(() => {
      pollScheduled = false;
      pollTimer = null;
      void pollJob();
    }, pollDelayMs);
  }

  async function pollJob(): Promise<void> {
    if (!state.open || pollStopped || state.view !== "progress" || !state.job || isJobTerminal(state.job.status)) {
      return;
    }
    if (doc.hidden) {
      return;
    }
    if (pollAbort) {
      pollAbort.abort();
    }
    const ctrl = new AbortController();
    pollAbort = ctrl;
    const seq = ++pollSeq;
    const jobId = state.job.job_id;
    try {
      const resp = await fetchFn(`/api/claude-import/jobs/${encodeURIComponent(jobId)}`, {
        method: "GET",
        credentials: "same-origin",
        signal: ctrl.signal,
      });
      const text = await resp.text();
      if (!state.open || seq !== pollSeq || !state.job || state.job.job_id !== jobId) {
        return;
      }
      if (!resp.ok) {
        state.jobPollError = parseApiError(resp.status, text, t("js.claude_import.job_failed"));
        if (resp.status >= 400 && resp.status < 500 && resp.status !== 408 && resp.status !== 429) {
          pollStopped = true;
          clearPollTimer();
        } else {
          pollDelayMs = Math.min(15000, pollDelayMs * 2);
        }
        renderProgress();
        scheduleNextPoll();
        return;
      }
      const nextJob = JSON.parse(text) as ClaudeImportJobResponse;
      state.jobPollError = "";
      pollDelayMs = pollIntervalMs;
      state.job = nextJob;
      if (nextJob.status === "done") {
        clearPollTimer();
        state.view = "done";
        renderAll();
        return;
      }
      if (isJobTerminal(nextJob.status)) {
        clearPollTimer();
        renderProgress();
        return;
      }
      renderProgress();
      scheduleNextPoll();
    } catch (err) {
      if (isAbortError(err) || !state.open || seq !== pollSeq) {
        return;
      }
      state.jobPollError = err instanceof Error ? err.message : String(err);
      pollDelayMs = Math.min(15000, pollDelayMs * 2);
      renderProgress();
      scheduleNextPoll();
    }
  }

  async function startImportJob(): Promise<void> {
    if (!state.open || !state.detail || !state.selection || state.postPending) {
      return;
    }
    const submission = ++submissionSeq;
    pollStopped = false;
    pollDelayMs = pollIntervalMs;
    state.postPending = true;
    state.postError = "";
    state.cancelPending = false;
    state.cancelConflict = false;
    state.jobPollError = "";
    renderPickerFooter();

    const payload = buildJobRequestBody(state.selection, state.detail.launch);
    try {
      const resp = await fetchFn("/api/claude-import/jobs", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(payload),
      });
      const text = await resp.text();
      if (!state.open || submission !== submissionSeq) {
        return;
      }
      state.postPending = false;
      if (!resp.ok) {
        state.view = "picker";
        state.postError = parseApiError(resp.status, text, t("js.claude_import.job_failed"));
        renderAll();
        return;
      }
      const job = JSON.parse(text) as ClaudeImportJobResponse;
      state.job = job;
      if (job.status === "done") {
        state.view = "done";
        renderAll();
        return;
      }
      state.view = "progress";
      renderAll();
      scheduleNextPoll();
    } catch (err) {
      if (!state.open || submission !== submissionSeq) {
        return;
      }
      state.postPending = false;
      state.view = "picker";
      state.postError = err instanceof Error ? err.message : String(err);
      renderAll();
    }
  }

  async function cancelCurrentJob(): Promise<void> {
    if (!state.open || !state.job || state.cancelPending || state.cancelConflict) {
      return;
    }
    const jobId = state.job.job_id;
    state.cancelPending = true;
    renderProgress();
    try {
      const resp = await fetchFn(`/api/claude-import/jobs/${encodeURIComponent(jobId)}`, {
        method: "DELETE",
        credentials: "same-origin",
      });
      const text = await resp.text();
      if (!state.open || !state.job || state.job.job_id !== jobId) {
        return;
      }
      state.cancelPending = false;
      if (resp.status === 409) {
        state.cancelConflict = true;
        // Conflict bodies contain only partial status; fetch the full result.
        clearPollTimer();
        renderProgress();
        await pollJob();
        return;
      }
      if (resp.ok) {
        clearPollTimer();
        if (pollAbort) {
          pollAbort.abort();
          pollAbort = null;
        }
        state.job = { ...state.job, status: "cancelled" };
        renderProgress();
        return;
      }
      state.jobPollError = parseApiError(resp.status, text, t("js.claude_import.job_failed"));
      renderProgress();
    } catch (err) {
      if (!state.open) {
        return;
      }
      state.cancelPending = false;
      state.jobPollError = err instanceof Error ? err.message : String(err);
      renderProgress();
    }
  }

  function open(detail: ClaudeImportOpenDetail): void {
    abortInFlight();
    const active = doc.activeElement as HTMLElement | null;
    previousFocus = active && typeof active.focus === "function" ? active : null;
    pollStopped = false;
    pollDelayMs = pollIntervalMs;
    state.open = true;
    state.view = "picker";
    state.detail = detail;
    state.query = "";
    state.page = 1;
    state.total = 0;
    state.sourceDirs = [];
    state.searchTruncated = false;
    state.items = [];
    state.listLoading = true;
    state.listLoadedOnce = false;
    state.listError = "";
    state.selection = null;
    state.manualError = "";
    state.previewStatus = "idle";
    state.previewData = null;
    state.previewError = "";
    state.postPending = false;
    state.postError = "";
    state.job = null;
    state.cancelPending = false;
    state.cancelConflict = false;
    state.jobPollError = "";

    searchInput.value = "";
    manualInput.value = "";
    setManualOpen(false);
    scrim.hidden = false;
    renderAll();
    if (typeof searchInput.focus === "function") {
      searchInput.focus();
    }
    void loadSessions();
  }

  function close(): void {
    if (!state.open) {
      return;
    }
    abortInFlight();
    state.open = false;
    scrim.hidden = true;
    if (previousFocus && previousFocus.isConnected && typeof previousFocus.focus === "function") {
      previousFocus.focus();
    }
    previousFocus = null;
  }

  function onOpenEvent(ev: Event): void {
    const custom = ev as CustomEvent<ClaudeImportOpenDetail>;
    if (!custom.detail || !custom.detail.launch) {
      return;
    }
    open(custom.detail);
  }

  function onVisibilityChange(): void {
    if (!state.open || pollStopped || state.view !== "progress" || !state.job || isJobTerminal(state.job.status)) {
      return;
    }
    if (doc.hidden) {
      clearPollTimer();
      if (pollAbort) {
        pollAbort.abort();
        pollAbort = null;
      }
      return;
    }
    void pollJob();
  }

  function onDialogKeydown(ev: KeyboardEvent): void {
    if (!state.open) {
      return;
    }
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation();
      close();
      return;
    }
    if (ev.key === "Tab") {
      const nodes = Array.from(
        dialog.querySelectorAll<HTMLElement>("button, input, [tabindex]"),
      ).filter(isFocusable);
      if (nodes.length === 0) {
        return;
      }
      const first = nodes[0];
      const last = nodes[nodes.length - 1];
      if (!first || !last) {
        return;
      }
      if (ev.shiftKey && doc.activeElement === first) {
        ev.preventDefault();
        last.focus();
      } else if (!ev.shiftKey && doc.activeElement === last) {
        ev.preventDefault();
        first.focus();
      }
    }
  }

  // Event wiring
  closeBtn.addEventListener("click", close);
  cancelBtn.addEventListener("click", close);
  scrim.addEventListener("click", (ev) => {
    if (ev.target === scrim) {
      close();
    }
  });
  manualToggleBtn.addEventListener("click", () => {
    setManualOpen(!state.manualOpen);
    if (state.manualOpen && typeof manualInput.focus === "function") {
      manualInput.focus();
    }
  });
  manualApplyBtn.addEventListener("click", applyManualInput);
  manualClearBtn.addEventListener("click", clearManualSelection);
  manualInput.addEventListener("keydown", (ev) => {
    if (ev.key === "Enter") {
      ev.preventDefault();
      applyManualInput();
    }
  });
  searchInput.addEventListener("input", () => {
    state.query = searchInput.value;
    state.page = 1;
    searchDebouncer.schedule(() => {
      void loadSessions();
    });
  });
  prevBtn.addEventListener("click", () => {
    if (state.page > 1 && !state.listLoading) {
      state.page -= 1;
      void loadSessions();
    }
  });
  nextBtn.addEventListener("click", () => {
    const pages = computeTotalPages(state.total, CLAUDE_IMPORT_PAGE_SIZE);
    if (state.page < pages && !state.listLoading) {
      state.page += 1;
      void loadSessions();
    }
  });
  importBtn.addEventListener("click", () => {
    void startImportJob();
  });
  jobCancelBtn.addEventListener("click", () => {
    void cancelCurrentJob();
  });
  jobRetryBtn.addEventListener("click", () => {
    void startImportJob();
  });
  progressBackBtn.addEventListener("click", () => {
    clearPollTimer();
    state.view = "picker";
    state.postError = "";
    state.jobPollError = "";
    renderAll();
  });
  reviewBtn.addEventListener("click", () => {
    state.view = "picker";
    renderAll();
  });
  openSessionBtn.addEventListener("click", () => {
    const sessionUrl = state.job?.session_url ?? "";
    const sessionId = state.job?.session_id ?? "";
    const onOpen = state.detail?.onOpenSession;
    if (!sessionUrl) {
      return;
    }
    close();
    if (typeof onOpen === "function") {
      onOpen(sessionUrl, sessionId);
      return;
    }
    navigateFn(sessionUrl);
  });

  dialog.addEventListener("keydown", onDialogKeydown);
  doc.addEventListener(CLAUDE_IMPORT_OPEN_EVENT, onOpenEvent);
  doc.addEventListener("visibilitychange", onVisibilityChange);

  const handle: ClaudeImportPickerHandle = {
    open,
    close,
    destroy(): void {
      close();
      doc.removeEventListener(CLAUDE_IMPORT_OPEN_EVENT, onOpenEvent);
      doc.removeEventListener("visibilitychange", onVisibilityChange);
      if (scrim.parentNode) {
        scrim.parentNode.removeChild(scrim);
      }
      if (docRecord[MOUNTED_FLAG] === handle) {
        delete docRecord[MOUNTED_FLAG];
      }
    },
  };

  if (!options.fetch && !options.timers) {
    docRecord[MOUNTED_FLAG] = handle;
  }
  return handle;
}
