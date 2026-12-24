// Board/quick-match/prefix search, result windowing, selection, debounce,
// and async prefix controller for the unified Command Search modal.

import {
  compareQuickMatches,
  mergeRanked,
  parseCommandInput,
  rankQuickMatches,
  stepKeyNavigation,
  type ParsedInput,
  type PrefixKey,
  type QueryTracker,
  type RankedQuickMatch,
} from "./command-modal-state.ts";
import {
  boardHitToQuickMatch,
  boardHitToResult,
  buildQuickMatchCandidates,
  compareBoardResults,
  normalizeBoardRows,
  queryBoardPrefix,
  queryBoardSearch,
  queryCommandsPrefix,
  queryConvSearch,
  queryFileContent,
  queryFileFind,
  queryHelpPrefix,
  queryJumpPrefix,
  queryTrackerAndAudit,
  type BoardIndexRow,
  type BoardPickOrigin,
  type BoardSearchMode,
  type CommandResultItem,
  type CoreActionItem,
  type FetchLike,
  type SettingsActionSpec,
  type UcmdItem,
} from "./command-modal-adapters.ts";
import {
  QUICK_WINDOW,
  RESULT_WINDOW,
  createResultWindowObserver,
  redrawKeepingFocus,
  renderPrefixResults,
  renderQuickStrip,
  revealRow,
  setNotice,
  setRowSelected,
  windowStart,
  type ModalElements,
  type ResultWindow,
  type ResultWindowObserver,
} from "./command-modal-render.ts";
import {
  buildCoreActions,
  defaultSettingsSpecs,
  resolveLeadFromDOM,
  type CompactComposerInstance,
  type HostWindow,
  type SessionWindowLike,
} from "./command-modal-host.ts";

// The daemon half of the current quick, `@` or `:` query. A repeat of the same
// key starts from the hits already on screen, so an incomplete or failed answer
// never empties the list.
interface BoardSearch {
  readonly key: string;
  readonly lead: string;
  readonly mode: BoardSearchMode;
  readonly query: string;
  quick: readonly RankedQuickMatch[];
  items: readonly CommandResultItem[];
  pending: boolean;
  notice: "" | "updated" | "error";
}

export interface CommandModalSearchRuntime {
  readonly win: HostWindow;
  readonly doc: Document;
  readonly tr: (key: string, ...args: string[]) => string;
  readonly fetchFn: FetchLike;
  readonly queryTracker: QueryTracker;
  readonly els: ModalElements | null;
  readonly composer: CompactComposerInstance | null;
  readonly openState: boolean;
  readonly composing: boolean;
  readonly activeLeadRid: string;
  readonly activeSessionWin: SessionWindowLike | null;
  inputValue(): string;
  setInputValue(val: string, persist?: boolean): void;
  announce(msg: string): void;
  focusInput(): void;
  scheduleDraft(value: string): void;
  syncComposerFromState(parsed?: ParsedInput): void;
  submitChatPrompt(prompt: string): Promise<void>;
  handleEscape(): void;
  close(): void;
  showForLead(initialPrefix?: PrefixKey): void;
}

export interface CommandModalSearchApi {
  attachResultObserver(resultList: HTMLElement): void;
  cancelLocal(): void;
  flushLocal(): void;
  clearAsyncTimer(): void;
  loadUcmdsForLead(leadRid: string): Promise<void>;
  retryBoardSearch(): void;
  pageQuickMatches(): void;
  submitPrefix(): void;
  handleInputChange(skipDraftSave?: boolean): void;
  handleComposerKeyDown(ev: KeyboardEvent): boolean | void;
  clearBoardAndLocalRows(): void;
  clearBoardAndEnterPending(): void;
  clearUcmds(): void;
  resetCachesOnOpen(): void;
  resetOnClose(): void;
}

export function createCommandModalSearchFlow(rt: CommandModalSearchRuntime): CommandModalSearchApi {
  const { win, doc, tr, fetchFn, queryTracker } = rt;

  let cachedUcmds: UcmdItem[] = [];
  let ucmdLeadRid = "";

  let selectedIndex = -1;
  // Identity behind selectedIndex, so a selection survives arriving results.
  let selectedId = "";
  let quickMatches: RankedQuickMatch[] = [];
  let quickStart = 0;
  let quickRows: readonly HTMLElement[] = [];
  let prefixItems: CommandResultItem[] = [];
  let resultStart = 0;
  let resultView: ResultWindow | null = null;
  let resultObserver: ResultWindowObserver | null = null;
  let prefixState: { prefix: PrefixKey; loading: boolean; errorText: string; emptyText: string } | null = null;
  let board: BoardSearch | null = null;
  // Enter pressed before the board answered: open its first result on arrival.
  let enterPending = false;
  let localRows: readonly BoardIndexRow[] | null = null;
  let asyncTimer: number | null = null;
  let localTimer: number | null = null;
  let localSeq = 0;
  let pendingLocal: (() => void) | null = null;
  let settingsCache: SettingsActionSpec[] | null = null;
  let coreCache: CoreActionItem[] | null = null;
  let candidateCache: ReturnType<typeof buildQuickMatchCandidates> | null = null;
  const emptyBoardRows: readonly BoardIndexRow[] = [];
  let candidateRows: readonly BoardIndexRow[] | null = null;
  let candidateCommands: UcmdItem[] | null = null;
  let quickSignature = "";
  let loadingPrefix: PrefixKey | null = null;

  function cancelLocal(): void {
    localSeq++;
    if (localTimer !== null) win.clearTimeout(localTimer);
    localTimer = null;
    pendingLocal = null;
  }

  function flushLocal(): void {
    const work = pendingLocal;
    cancelLocal();
    work?.();
  }

  async function loadUcmdsForLead(leadRid: string): Promise<void> {
    if (!leadRid) {
      cachedUcmds = [];
      ucmdLeadRid = "";
      return;
    }
    if (ucmdLeadRid === leadRid && cachedUcmds.length > 0) return;
    const bridgeList = rt.activeSessionWin?.WsUcmdBridge?.list?.();
    if (Array.isArray(bridgeList) && bridgeList.length > 0) {
      cachedUcmds = bridgeList;
      ucmdLeadRid = leadRid;
      return;
    }
    try {
      const resp = await fetchFn(`/s/${encodeURIComponent(leadRid)}/user-commands`, {
        credentials: "same-origin",
        cache: "no-store",
      });
      if (!resp.ok || leadRid !== rt.activeLeadRid) return;
      const data = (await resp.json()) as { commands?: UcmdItem[] };
      if (leadRid !== rt.activeLeadRid) return;
      cachedUcmds = Array.isArray(data?.commands) ? data.commands : [];
      ucmdLeadRid = leadRid;
      refreshLocalMatches();
    } catch {
      // Leave cached list empty on failure.
    }
  }

  function executeBoardPick(row: BoardIndexRow, origin: BoardPickOrigin): void {
    if (row.kind === "session" && row.href) {
      rt.close();
      navigateTo(row.href);
      return;
    }
    const lead = resolveLeadFromDOM(win);
    if (lead.rid !== rt.activeLeadRid) {
      // The row belongs to a session that is no longer shown.
      rt.showForLead();
      return;
    }
    // Closing first restores focus before the landing takes it. The bridge owns
    // the navigation from here, including loading a target that is not mounted.
    rt.close();
    void lead.win?.WsBoardPaletteBridge?.pick(row, { keep: false, origin });
  }

  function navigateTo(href: string, entryId?: string): void {
    const hostApi = win.WsShellHost;
    if (hostApi && typeof hostApi.navigate === "function") {
      hostApi.navigate(href, entryId);
      return;
    }
    const dest = entryId ? `${href}#${encodeURIComponent(entryId)}` : href;
    win.location.assign(dest);
  }

  function executeCoreAction(id: string): void {
    rt.close();
    const hostApi = win.WsShellHost;
    if (id === "theme") hostApi?.toggleTheme?.();
    else if (id === "settings") hostApi?.openSettings?.();
    else if (id === "rail") hostApi?.toggleRail?.();
    else if (id === "reload") hostApi?.reloadFrame?.();
    else if (id === "home") hostApi?.goHome?.();
  }

  function executeSetting(spec: SettingsActionSpec): void {
    rt.close();
    const hostApi = win.WsShellHost;
    if (hostApi && typeof hostApi.openSettings === "function") {
      hostApi.openSettings(spec.section, spec.key);
    } else {
      win.location.assign(`/settings?section=${encodeURIComponent(spec.section)}`);
    }
  }

  function executeUcmd(action: "run" | "ask" | "edit", item: UcmdItem): void {
    const bridge = rt.activeSessionWin?.WsUcmdBridge;
    rt.close();
    if (!bridge) return;
    if (action === "run") bridge.run(item);
    else if (action === "ask") bridge.ask(item);
    else bridge.edit(item);
  }

  function select(index: number, items: readonly { readonly id: string }[]): void {
    selectedIndex = index;
    selectedId = items[index]?.id ?? "";
  }

  function reselect(items: readonly { readonly id: string }[]): void {
    select(selectedId ? items.findIndex((item) => item.id === selectedId) : -1, items);
  }

  // Rail sessions and unsent drafts, read once per open.
  function readLocalRows(): readonly BoardIndexRow[] {
    if (localRows) return localRows;
    const bridge = rt.activeSessionWin?.WsBoardPaletteBridge;
    if (!bridge) return emptyBoardRows;
    const rows = normalizeBoardRows(bridge.rows());
    localRows = rows.length ? rows : emptyBoardRows;
    return localRows;
  }

  function boardNotice(count: number): string {
    if (board?.notice === "updated") return tr("js.cq.board.updated");
    if (board?.notice === "error") return tr("js.cq.error");
    return board?.pending && count > 0 ? tr("js.cq.loading") : "";
  }

  function retryBoardSearch(): void {
    if (!rt.openState || rt.composing) return;
    if (pendingLocal) flushLocal();
    else runSearch(parseCommandInput(rt.inputValue()));
    rt.focusInput();
  }

  function clearQuickMatches(): void {
    quickMatches = [];
    quickRows = [];
    quickSignature = "";
    rt.els?.quickList.replaceChildren();
    if (rt.els) rt.els.quickStrip.hidden = true;
  }

  function showQuickMatches(query: string): void {
    settingsCache ??= defaultSettingsSpecs(tr, win);
    coreCache ??= buildCoreActions(tr);
    const rows = readLocalRows();
    if (!candidateCache || candidateRows !== rows || candidateCommands !== cachedUcmds) {
      candidateCache = buildQuickMatchCandidates(rows, cachedUcmds, settingsCache, coreCache).map(c => ({
        ...c,
        preparedSearch: { title: c.title.toLocaleLowerCase(), extra: (c.searchText || c.subtitle || "").toLocaleLowerCase() },
      }));
      candidateRows = rows;
      candidateCommands = cachedUcmds;
    }
    const local = rankQuickMatches(query, candidateCache, Infinity);
    quickMatches = board ? mergeRanked(local, board.quick, compareQuickMatches) : local;
    reselect(quickMatches);
    renderQuickMatches();
  }

  function renderQuickMatches(): void {
    if (!rt.els) return;
    const strip = rt.els;
    quickStart = windowStart(quickStart, selectedIndex, quickMatches.length, QUICK_WINDOW);
    const start = quickStart;
    const shown = quickMatches.slice(start, start + QUICK_WINDOW);
    const signature = JSON.stringify([start, quickMatches.length, shown.map((m) => [m.id, m.title, m.subtitle])]);
    if (signature === quickSignature) {
      quickRows.forEach((row, offset) => setRowSelected(row, start + offset === selectedIndex));
    } else {
      quickSignature = signature;
      redrawKeepingFocus(doc, () => {
        quickRows = renderQuickStrip(strip, quickMatches, start, selectedIndex, (index, origin) => {
          if (!rt.openState || rt.composing || parseCommandInput(rt.inputValue()).mode !== "hybrid") return;
          const id = shown[index - start]?.id;
          flushLocal();
          const current = quickMatches.findIndex(m => m.id === id);
          if (current >= 0) executeQuickMatch(current, origin);
        }, win.WsUcmdCard);
      }, () => quickRows, rt.focusInput);
    }
    const notice = boardNotice(quickMatches.length);
    setNotice(strip.quickNotice, notice, Boolean(board?.notice));
    strip.quickStrip.hidden = quickMatches.length === 0 && !notice;
  }

  function pageQuickMatches(): void {
    if (!rt.openState || rt.composing) return;
    if (pendingLocal) {
      flushLocal();
      return;
    }
    quickStart = quickStart + QUICK_WINDOW < quickMatches.length ? quickStart + QUICK_WINDOW : 0;
    select(-1, quickMatches);
    renderQuickMatches();
  }

  function executeQuickMatch(index: number, origin: BoardPickOrigin): void {
    const m = quickMatches[index];
    if (!m) return;
    if (m.kind.startsWith("board-") || m.kind === "session") {
      executeBoardPick(m.payload as BoardIndexRow, origin);
    } else if (m.kind === "setting") {
      executeSetting(m.payload as SettingsActionSpec);
    } else if (m.kind === "command") {
      const payload = m.payload as UcmdItem | CoreActionItem;
      if ("line" in payload) executeUcmd("run", payload);
      else executeCoreAction(payload.id);
    }
  }

  // Enter or Send in prefix mode: the selected result, else the first one. The
  // first board result is known only once the daemon has answered.
  function submitPrefix(): void {
    flushLocal();
    if (selectedIndex < 0 && board?.pending) {
      enterPending = true;
      return;
    }
    executePrefixResult(Math.max(0, selectedIndex), "keyboard");
  }

  function executePrefixResult(index: number, origin: BoardPickOrigin): void {
    flushLocal();
    const item = prefixItems[index];
    if (!item) return;
    if (item.insertPrefix) {
      rt.setInputValue(item.insertPrefix);
      handleInputChange();
      rt.composer?.ta.focus();
      return;
    }
    if (item.boardRow) {
      executeBoardPick(item.boardRow, origin);
      return;
    }
    if (item.ucmd) {
      executeUcmd("run", item.ucmd);
      return;
    }
    if (item.coreActionId) {
      executeCoreAction(item.coreActionId);
      return;
    }
    if (item.setting) {
      executeSetting(item.setting);
      return;
    }
    if (item.convHit) {
      const hit = item.convHit;
      rt.close();
      if (hit.session_id === rt.activeLeadRid && rt.activeSessionWin?.wsJumpToEntry) {
        rt.activeSessionWin.wsJumpToEntry(hit.entry_id);
      } else {
        navigateTo(`/s/${encodeURIComponent(hit.session_id)}`, hit.entry_id);
      }
      return;
    }
    if (item.filePath) {
      rt.close();
      rt.activeSessionWin?.WsPreview?.open(item.filePath, item.fileLine ? { line: item.fileLine } : undefined);
      return;
    }
    if (item.auditHit) {
      rt.close();
      if (item.auditHit.event_id && rt.activeSessionWin?.WsAudit?.openEvent) {
        rt.activeSessionWin.WsAudit.openEvent(item.auditHit.event_id);
      } else if (item.auditHit.call_id && rt.activeSessionWin?.WsAudit?.openCall) {
        rt.activeSessionWin.WsAudit.openCall(item.auditHit.call_id);
      }
      return;
    }
    if (item.trackerHit) {
      rt.close();
      const th = item.trackerHit;
      rt.activeSessionWin?.WsTracker?.openItem?.(th.store, th.item, th.comment ? { focus: th.comment } : undefined);
    }
  }

  function renderCurrentPrefix(prefix: PrefixKey, loading: boolean, errorText: string, emptyText: string): void {
    if (!loading) loadingPrefix = null;
    prefixState = { prefix, loading, errorText, emptyText };
    drawPrefixResults(true);
  }

  function drawPrefixResults(reveal: boolean): void {
    if (!rt.els || !prefixState) return;
    const stage = rt.els;
    const state = prefixState;
    resultStart = windowStart(resultStart, reveal ? selectedIndex : -1, prefixItems.length, RESULT_WINDOW, RESULT_WINDOW / 2);
    const ids = prefixItems.map(item => item.id);
    const activateCommand = (action: "run" | "ask" | "edit", command: UcmdItem) => {
      if (!rt.openState || rt.composing) return;
      flushLocal();
      const current = prefixItems.find(item => item.ucmd?.id === command.id)?.ucmd;
      if (current) executeUcmd(action, current);
    };
    redrawKeepingFocus(doc, () => {
      resultView = renderPrefixResults(stage, {
        ...state,
        items: prefixItems,
        start: resultStart,
        selectedIndex,
        reveal,
        rowPitch: resultObserver?.pitch(),
        tr,
        ucmdCard: win.WsUcmdCard ?? null,
        onPick: (i, origin) => {
          if (!rt.openState || rt.composing) return;
          const id = ids[i];
          flushLocal();
          const current = prefixItems.findIndex(item => item.id === id);
          if (current >= 0) executePrefixResult(current, origin);
        },
        onUcmdRun: (u) => activateCommand("run", u),
        onUcmdAsk: (u) => activateCommand("ask", u),
        onUcmdEdit: (u) => activateCommand("edit", u),
      });
    }, () => resultView?.rows ?? [], rt.focusInput);
    setNotice(stage.prefixNotice, boardNotice(prefixItems.length), Boolean(board?.notice));
    if (resultView) resultObserver?.watch(resultView, prefixItems.length);
  }

  function shiftResultWindow(start: number): void {
    // Rows of a superseded query stay visible while typing but no longer scroll.
    if (!rt.openState || prefixItems.length === 0) return;
    resultStart = start;
    drawPrefixResults(false);
  }

  function moveResultSelection(index: number): void {
    select(index, prefixItems);
    const view = resultView;
    if (!view || index >= view.start + view.rows.length || (index >= 0 && index < view.start)) {
      drawPrefixResults(true);
      return;
    }
    view.rows.forEach((row, offset) => setRowSelected(row, view.start + offset === index));
    revealRow(view.rows[index - view.start]);
  }

  function showCommandResults(query: string): void {
    prefixItems = queryCommandsPrefix(query, cachedUcmds, settingsCache ??= defaultSettingsSpecs(tr, win), coreCache ??= buildCoreActions(tr));
    reselect(prefixItems);
    renderCurrentPrefix(">", false, "", tr("js.cq.empty.results"));
  }

  function showBoardResults(prefix: "@" | ":", query: string): void {
    const rows = readLocalRows();
    const local = prefix === "@" ? queryBoardPrefix(query, rows) : queryJumpPrefix(query, rows);
    prefixItems = board ? mergeRanked(local, board.items, compareBoardResults) : local;
    reselect(prefixItems);
    const loading = Boolean(board?.pending) && prefixItems.length === 0;
    const emptyText = !rt.activeLeadRid ? tr("js.cq.empty.lead") : board?.notice ? "" : tr("js.cq.empty.results");
    renderCurrentPrefix(prefix, loading, "", emptyText);
  }

  // Re-ranks browser-side candidates without restarting the board search.
  function refreshLocalMatches(): void {
    if (!rt.openState || rt.composing || pendingLocal) return;
    const parsed = parseCommandInput(rt.inputValue());
    if (parsed.mode === "hybrid" && parsed.query) showQuickMatches(parsed.query);
    else if (parsed.prefix === ">") showCommandResults(parsed.query);
  }

  function clearAsyncTimer(): void {
    if (asyncTimer !== null) win.clearTimeout(asyncTimer);
    asyncTimer = null;
  }

  function boardModeOf(parsed: ParsedInput): BoardSearchMode | null {
    if (!rt.activeLeadRid) return null;
    if (parsed.mode === "hybrid") return parsed.query ? "quick" : null;
    if (parsed.prefix === "@") return "board";
    return parsed.prefix === ":" ? "jump" : null;
  }

  function startBoardSearch(parsed: ParsedInput): void {
    const mode = boardModeOf(parsed);
    if (!mode) {
      board = null;
      return;
    }
    const key = `${rt.activeLeadRid}\n${mode}\n${parsed.query}`;
    const shown = board?.key === key ? board : null;
    const search: BoardSearch = {
      key,
      lead: rt.activeLeadRid,
      mode,
      query: parsed.query,
      quick: shown?.quick ?? [],
      items: shown?.items ?? [],
      pending: true,
      notice: "",
    };
    board = search;
    clearAsyncTimer();
    const token = queryTracker.begin();
    asyncTimer = win.setTimeout(() => {
      asyncTimer = null;
      if (token.isCurrent()) void runBoardSearch(search, token);
    }, 110);
  }

  async function runBoardSearch(
    search: BoardSearch,
    token: { signal: AbortSignal; isCurrent(): boolean },
  ): Promise<void> {
    let notice: BoardSearch["notice"] = "";
    try {
      const res = await queryBoardSearch(search.lead, search.mode, search.query, fetchFn, token.signal);
      if (!token.isCurrent() || board !== search) return;
      if (!res.complete) notice = "updated";
      else if (search.mode === "quick") search.quick = res.results.map(boardHitToQuickMatch);
      else search.items = res.results.map((hit) => boardHitToResult(search.mode === "board" ? "@" : ":", hit));
    } catch {
      if (!token.isCurrent() || board !== search) return;
      notice = "error";
    }
    if (resolveLeadFromDOM(win).rid !== rt.activeLeadRid) {
      // The shell switched sessions behind the modal: rebind to the new lead.
      rt.showForLead();
      return;
    }
    search.pending = false;
    search.notice = notice;
    const pick = enterPending && !notice;
    enterPending = false;
    if (search.mode === "quick") showQuickMatches(search.query);
    else showBoardResults(search.mode === "board" ? "@" : ":", search.query);
    if (notice) rt.announce(boardNotice(0));
    else if (pick) executePrefixResult(Math.max(0, selectedIndex), "keyboard");
  }

  function handleInputChange(skipDraftSave = false): void {
    if (!rt.els || !rt.openState) return;
    const raw = rt.inputValue();
    if (!skipDraftSave) rt.scheduleDraft(raw);
    cancelLocal();
    clearAsyncTimer();
    queryTracker.cancel();
    const parsed = parseCommandInput(raw);
    selectedIndex = -1;
    selectedId = "";
    quickStart = 0;
    resultStart = 0;
    enterPending = false;
    // Rows remain visible during debounce, but cannot activate an older query.
    prefixItems = [];
    rt.els.quickStrip.querySelectorAll(".is-sel").forEach((node) => node.classList.remove("is-sel"));
    rt.syncComposerFromState(parsed);
    if (rt.composing) return;
    if (parsed.mode === "hybrid" && !parsed.query) {
      runSearch(parsed);
      return;
    }
    const local = parsed.mode === "hybrid" || ["?", ">", "@", ":"].includes(parsed.prefix || "");
    const seq = localSeq;
    const work = () => {
      if (!rt.openState || rt.composing || !rt.els) return;
      rt.els.resultList.scrollTop = 0;
      runSearch(parsed);
    };
    if (local) pendingLocal = work;
    localTimer = win.setTimeout(() => {
      localTimer = win.setTimeout(() => {
        localTimer = null;
        if (seq !== localSeq || !rt.openState || rt.composing) return;
        pendingLocal = null;
        work();
      }, 0);
    }, parsed.mode === "hybrid" ? 180 : local ? 70 : 0);
  }

  function runSearch(parsed: ParsedInput): void {
    if (!rt.els) return;
    startBoardSearch(parsed);
    // Non-destructive mode switching: hide chat stage when prefix is active,
    // keeping the mini-session iframe mounted and live.
    if (parsed.mode === "hybrid") {
      rt.els.chatStage.hidden = false;
      rt.els.prefixStage.hidden = true;
      prefixItems = [];
      resultObserver?.disconnect();
      loadingPrefix = null;
      if (parsed.query) showQuickMatches(parsed.query);
      else clearQuickMatches();
      return;
    }

    // Prefix mode: hide chat stage & quick strip, show full-body prefix results.
    rt.els.chatStage.hidden = true;
    rt.els.quickStrip.hidden = true;
    rt.els.prefixStage.hidden = false;
    quickMatches = [];

    const prefix = parsed.prefix as PrefixKey;
    const q = parsed.query;

    if (prefix === "?") {
      prefixItems = queryHelpPrefix(q, tr);
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.results"));
      return;
    }
    if (prefix === ">") {
      showCommandResults(q);
      return;
    }
    if (prefix === "@" || prefix === ":") {
      showBoardResults(prefix, q);
      return;
    }

    // Async prefixes (#, /, ", !) use monotonic query sequence + AbortController.
    if (!q && prefix !== "!") {
      prefixItems = [];
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.query"));
      return;
    }
    if ((prefix === "/" || prefix === '"') && !rt.activeLeadRid) {
      prefixItems = [];
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.lead"));
      return;
    }

    const token = queryTracker.begin();
    prefixItems = [];
    if (loadingPrefix !== prefix) renderCurrentPrefix(prefix, true, "", "");
    loadingPrefix = prefix;

    asyncTimer = win.setTimeout(() => {
      asyncTimer = null;
      if (!token.isCurrent()) return;
      void runAsyncPrefix(prefix, q, token);
    }, 110);
  }

  async function runAsyncPrefix(
    prefix: PrefixKey,
    q: string,
    token: { signal: AbortSignal; isCurrent(): boolean },
  ): Promise<void> {
    try {
      let items: CommandResultItem[] = [];
      if (prefix === "#") {
        const res = await queryConvSearch(q, fetchFn, token.signal);
        items = res.items;
      } else if (prefix === "/") {
        items = await queryFileFind(rt.activeLeadRid, q, fetchFn, token.signal);
      } else if (prefix === '"') {
        const res = await queryFileContent(rt.activeLeadRid, q, fetchFn, token.signal);
        items = res.items;
      } else if (prefix === "!") {
        const trackerFn = rt.activeSessionWin?.WsTracker?.searchAll
          ? (tq: string, sig?: AbortSignal) => rt.activeSessionWin!.WsTracker!.searchAll!(tq, sig)
          : null;
        items = await queryTrackerAndAudit(rt.activeLeadRid, q, fetchFn, trackerFn, token.signal);
      }
      if (!token.isCurrent()) return;
      prefixItems = items;
      select(-1, prefixItems);
      renderCurrentPrefix(prefix, false, "", tr("js.cq.empty.results"));
    } catch (err) {
      if (!token.isCurrent()) return;
      if (err instanceof DOMException && err.name === "AbortError") return;
      prefixItems = [];
      renderCurrentPrefix(prefix, false, tr("js.cq.error"), "");
    }
  }

  function handleComposerKeyDown(ev: KeyboardEvent): boolean | void {
    if (ev.isComposing || ev.keyCode === 229) return;
    if (ev.key === "Escape") {
      ev.preventDefault();
      ev.stopPropagation();
      rt.handleEscape();
      return true;
    }
    const parsed = parseCommandInput(rt.inputValue());
    const hybrid = parsed.mode === "hybrid";
    const enter = ev.key === "Enter" && !ev.shiftKey && !ev.ctrlKey && !ev.metaKey && !ev.altKey;
    const move = ev.key === "ArrowDown" || ev.key === "ArrowUp" || (!hybrid && (ev.key === "PageDown" || ev.key === "PageUp"));
    if (!enter && !move) return;
    if (enter && !hybrid) {
      ev.preventDefault();
      ev.stopPropagation();
      submitPrefix();
      return true;
    }
    if (move) {
      flushLocal();
      enterPending = false;
    }
    const out = stepKeyNavigation({
      mode: parsed.mode,
      // The first ArrowDown enters the page of the strip that is on screen.
      selectedIndex: hybrid && selectedIndex < 0 && ev.key === "ArrowDown" ? quickStart - 1 : selectedIndex,
      itemCount: hybrid ? quickMatches.length : prefixItems.length,
      key: ev.key,
      text: parsed.query,
    });
    if (!out.handled) return;
    ev.preventDefault();
    ev.stopPropagation();
    if (out.action === "move") {
      if (hybrid) {
        select(out.selectedIndex, quickMatches);
        renderQuickMatches();
      } else {
        moveResultSelection(out.selectedIndex);
      }
    } else if (out.action === "submit-chat") {
      void rt.submitChatPrompt(out.text);
    } else if (out.action === "pick-quick") {
      executeQuickMatch(out.index, "keyboard");
    }
    return true;
  }

  return {
    attachResultObserver: (resultList) => {
      resultObserver = createResultWindowObserver(win, resultList, shiftResultWindow);
    },
    cancelLocal,
    flushLocal,
    clearAsyncTimer,
    loadUcmdsForLead,
    retryBoardSearch,
    pageQuickMatches,
    submitPrefix,
    handleInputChange,
    handleComposerKeyDown,
    clearBoardAndLocalRows: () => {
      board = null;
      localRows = null;
    },
    clearBoardAndEnterPending: () => {
      board = null;
      enterPending = false;
    },
    clearUcmds: () => {
      cachedUcmds = [];
      ucmdLeadRid = "";
    },
    resetCachesOnOpen: () => {
      settingsCache = null;
      coreCache = null;
      candidateCache = null;
      localRows = null;
      quickSignature = "";
    },
    resetOnClose: () => {
      resultObserver?.disconnect();
      resultView = null;
      prefixItems = [];
      rt.els?.resultList.replaceChildren();
      clearQuickMatches();
      localRows = null;
      candidateCache = null;
      candidateRows = null;
    },
  };
}
