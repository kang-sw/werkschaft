import {
  buildJobSteps,
  buildPreviewQuery,
  buildSessionsQuery,
  buildTargetSummary,
  CLAUDE_IMPORT_LARGE_BYTES,
  CLAUDE_IMPORT_PAGE_SIZE,
  computeTotalPages,
  extractSessionIdPrefix,
  formatByteSize,
  formatRelativeTime,
  parseApiError,
  validateManualSource,
  type ClaudeImportListResponse,
  type ClaudeImportPreviewResponse,
  type ClaudeImportSessionItem,
  type ClaudeImportSourceSelection,
  type TimerLike,
  type TranslateFn,
} from "./claude-import-picker-model.ts";
import {
  clearNode,
  el,
  isAbortError,
  STEP_I18N_KEY,
  type PickerState,
} from "./claude-import-picker-types.ts";

export interface PickerRuntime {
  pollAbort: AbortController | null;
  pollTimer: unknown;
  pollScheduled: boolean;
  pollSeq: number;
  submissionSeq: number;
  pollStopped: boolean;
}

export interface RenderRefs {
  workspaceCode: HTMLElement;
  sourceDirsEl: HTMLElement;
  manualToggleBtn: HTMLButtonElement;
  manualPanel: HTMLElement;
  manualInput: HTMLInputElement;
  manualClearBtn: HTMLButtonElement;
  manualActiveEl: HTMLElement;
  manualErrorEl: HTMLElement;
  pickerView: HTMLElement;
  matchCountEl: HTMLElement;
  split: HTMLElement;
  listEl: HTMLElement;
  pager: HTMLElement;
  prevBtn: HTMLButtonElement;
  pagerInfoEl: HTMLElement;
  nextBtn: HTMLButtonElement;
  previewMetaEl: HTMLElement;
  previewBody: HTMLElement;
  postErrorEl: HTMLElement;
  targetVal: HTMLElement;
  importBtn: HTMLButtonElement;
  progressView: HTMLElement;
  progressBarTrack: HTMLElement;
  progressBarFill: HTMLElement;
  stepListEl: HTMLElement;
  cancelNoticeEl: HTMLElement;
  jobErrorEl: HTMLElement;
  progressBackBtn: HTMLButtonElement;
  jobRetryBtn: HTMLButtonElement;
  jobCancelBtn: HTMLButtonElement;
  doneView: HTMLElement;
  summaryBox: HTMLElement;
  snapshotsBox: HTMLElement;
  doneTargetVal: HTMLElement;
  openSessionBtn: HTMLButtonElement;
}

export interface RenderCtx {
  doc: Document;
  t: TranslateFn;
  fetchFn: typeof fetch;
  timers: TimerLike;
  nowFn: () => number;
  state: PickerState;
  runtime: PickerRuntime;
  searchDebouncer: { cancel: () => void };
  refs: RenderRefs;
}

export interface PickerView {
  clearPollTimer(): void;
  abortInFlight(): void;
  setManualOpen(open: boolean): void;
  renderPickerFooter(): void;
  renderProgress(): void;
  renderAll(): void;
  loadSessions(): Promise<void>;
  applyManualInput(): void;
  clearManualSelection(): void;
}

export function createPickerView(ctx: RenderCtx): PickerView {
  const { doc, t, fetchFn, timers, nowFn, state, runtime, searchDebouncer, refs } = ctx;
  const {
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
  } = refs;

  let listAbort: AbortController | null = null;
  let previewAbort: AbortController | null = null;
  let listSeq = 0;
  let previewSeq = 0;
  let renderedSteps = "";

  function clearPollTimer(): void {
    if (runtime.pollScheduled) {
      timers.clearTimeout(runtime.pollTimer);
      runtime.pollScheduled = false;
      runtime.pollTimer = null;
    }
  }

  function abortInFlight(): void {
    runtime.submissionSeq++;
    runtime.pollSeq++;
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
    if (runtime.pollAbort) {
      runtime.pollAbort.abort();
      runtime.pollAbort = null;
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
      runtime.pollStopped && state.job ? { ...state.job, status: "failed" } : state.job,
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

    progressBackBtn.hidden = !failedOrCancelled && !runtime.pollStopped;
    jobRetryBtn.hidden = !failedOrCancelled;
    jobCancelBtn.hidden = failedOrCancelled || runtime.pollStopped;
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

  return {
    clearPollTimer,
    abortInFlight,
    setManualOpen,
    renderPickerFooter,
    renderProgress,
    renderAll,
    loadSessions,
    applyManualInput,
    clearManualSelection,
  };
}
