import {
  buildJobRequestBody,
  CLAUDE_IMPORT_DEBOUNCE_MS,
  CLAUDE_IMPORT_OPEN_EVENT,
  CLAUDE_IMPORT_PAGE_SIZE,
  CLAUDE_IMPORT_POLL_INTERVAL_MS,
  computeTotalPages,
  createDebouncer,
  isJobTerminal,
  parseApiError,
  type ClaudeImportJobResponse,
  type ClaudeImportOpenDetail,
  type TimerLike,
} from "./claude-import-picker-model.ts";
import {
  el,
  isAbortError,
  isFocusable,
  makeTranslator,
  MOUNTED_FLAG,
  type PickerState,
} from "./claude-import-picker-types.ts";
import {
  createPickerView,
  type PickerRuntime,
} from "./claude-import-picker-view.ts";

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
  let pollDelayMs = pollIntervalMs;
  const runtime: PickerRuntime = {
    pollAbort: null,
    pollTimer: null,
    pollScheduled: false,
    pollSeq: 0,
    submissionSeq: 0,
    pollStopped: false,
  };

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

  const {
    clearPollTimer,
    abortInFlight,
    setManualOpen,
    renderPickerFooter,
    renderProgress,
    renderAll,
    loadSessions,
    applyManualInput,
    clearManualSelection,
  } = createPickerView({
    doc,
    t,
    fetchFn,
    timers,
    nowFn,
    state,
    runtime,
    searchDebouncer,
    refs: {
      workspaceCode,
      sourceDirsEl,
      manualToggleBtn,
      manualPanel,
      manualInput,
      manualClearBtn,
      manualActiveEl,
      manualErrorEl,
      pickerView,
      matchCountEl,
      split,
      listEl,
      pager,
      prevBtn,
      pagerInfoEl,
      nextBtn,
      previewMetaEl,
      previewBody,
      postErrorEl,
      targetVal,
      importBtn,
      progressView,
      progressBarTrack,
      progressBarFill,
      stepListEl,
      cancelNoticeEl,
      jobErrorEl,
      progressBackBtn,
      jobRetryBtn,
      jobCancelBtn,
      doneView,
      summaryBox,
      snapshotsBox,
      doneTargetVal,
      openSessionBtn,
    },
  });

  function scheduleNextPoll(): void {
    clearPollTimer();
    if (!state.open || runtime.pollStopped || state.view !== "progress" || !state.job || isJobTerminal(state.job.status)) {
      return;
    }
    if (doc.hidden) {
      return;
    }
    runtime.pollScheduled = true;
    runtime.pollTimer = timers.setTimeout(() => {
      runtime.pollScheduled = false;
      runtime.pollTimer = null;
      void pollJob();
    }, pollDelayMs);
  }

  async function pollJob(): Promise<void> {
    if (!state.open || runtime.pollStopped || state.view !== "progress" || !state.job || isJobTerminal(state.job.status)) {
      return;
    }
    if (doc.hidden) {
      return;
    }
    if (runtime.pollAbort) {
      runtime.pollAbort.abort();
    }
    const ctrl = new AbortController();
    runtime.pollAbort = ctrl;
    const seq = ++runtime.pollSeq;
    const jobId = state.job.job_id;
    try {
      const resp = await fetchFn(`/api/claude-import/jobs/${encodeURIComponent(jobId)}`, {
        method: "GET",
        credentials: "same-origin",
        signal: ctrl.signal,
      });
      const text = await resp.text();
      if (!state.open || seq !== runtime.pollSeq || !state.job || state.job.job_id !== jobId) {
        return;
      }
      if (!resp.ok) {
        state.jobPollError = parseApiError(resp.status, text, t("js.claude_import.job_failed"));
        if (resp.status >= 400 && resp.status < 500 && resp.status !== 408 && resp.status !== 429) {
          runtime.pollStopped = true;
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
      if (isAbortError(err) || !state.open || seq !== runtime.pollSeq) {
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
    const submission = ++runtime.submissionSeq;
    runtime.pollStopped = false;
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
      if (!state.open || submission !== runtime.submissionSeq) {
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
      if (!state.open || submission !== runtime.submissionSeq) {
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
        if (runtime.pollAbort) {
          runtime.pollAbort.abort();
          runtime.pollAbort = null;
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
    runtime.pollStopped = false;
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
    if (!state.open || runtime.pollStopped || state.view !== "progress" || !state.job || isJobTerminal(state.job.status)) {
      return;
    }
    if (doc.hidden) {
      clearPollTimer();
      if (runtime.pollAbort) {
        runtime.pollAbort.abort();
        runtime.pollAbort = null;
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
