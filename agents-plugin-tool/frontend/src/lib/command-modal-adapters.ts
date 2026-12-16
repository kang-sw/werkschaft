// Daemon whiteboard search, all 8 authoritative prefix adapters
// (?, >, @, :, #, /, ", !), and the mini-chat HTTP client.

import {
  PREFIX_TABLE,
  fuzzyScore,
  type PrefixKey,
  type QuickMatchCandidate,
  type QuickMatchKind,
  type RankedQuickMatch,
} from "./command-modal-state.ts";

export interface BoardIndexRow {
  readonly group?: number;
  readonly kind: string;
  readonly topic?: string;
  readonly id?: string;
  readonly entry?: string;
  readonly panel?: string;
  readonly entryKind?: string;
  readonly title: string;
  readonly hint?: string;
  readonly href?: string;
  readonly at?: number;
  // Renderable timeline entries after `entry` in its topic; absent without a seek anchor.
  readonly visibleAfter?: number;
  // Permits explicit historical navigation for settled items and answers, even without an anchor.
  readonly settled?: boolean;
}

export type BoardSearchMode = "quick" | "board" | "jump";

// One daemon match. Title and score are final for the requested mode; the hit
// itself is the navigation payload. `entry` is the exact identity of an entry
// and only a seek anchor for panels, items and answers.
export interface BoardSearchHit extends BoardIndexRow {
  readonly topic: string;
  readonly score: number;
  readonly indices?: readonly number[];
}

export interface BoardSearchResult {
  readonly revision: number;
  // False when the board kept changing during the scan; `results` is then empty.
  readonly complete: boolean;
  readonly results: readonly BoardSearchHit[];
}

export type BoardPickOrigin = "click" | "keyboard";

// Session-window bridge. `rows` returns only what the daemon cannot know (rail
// sessions and unsent drafts). `pick` may load its target asynchronously and
// outlives the modal; `cancelNavigation` is called only on a session switch.
export interface BoardPaletteBridge {
  rows(): BoardIndexRow[];
  pick(row: BoardIndexRow, opts: { keep?: boolean; origin: BoardPickOrigin }): void | Promise<void>;
  cancelNavigation?(): void;
}

export interface UcmdItem {
  readonly id: string;
  readonly label?: string;
  readonly description?: string;
  readonly line: string;
  readonly cwd?: string;
  readonly prompt?: string;
  readonly source?: string;
  readonly revision?: number;
}

export interface SettingsActionSpec {
  readonly key: string;
  readonly section: string;
  readonly label: string;
  readonly description?: string;
}

export interface CoreActionItem {
  readonly id: string;
  readonly title: string;
  readonly subtitle?: string;
  readonly keywords?: string;
}

export interface TrackerSearchHit {
  readonly store: string;
  readonly storeLabel?: string;
  readonly item: string;
  readonly alias?: string;
  readonly title: string;
  readonly status?: string;
  readonly excerpt?: string;
  readonly comment?: string;
}

export interface CommandResultItem {
  readonly id: string;
  readonly prefix: PrefixKey;
  readonly kind: string;
  readonly title: string;
  readonly subtitle?: string;
  readonly badge?: string;
  readonly meta?: string;
  readonly snippet?: string;
  readonly score?: number;
  readonly insertPrefix?: PrefixKey;
  readonly boardRow?: BoardIndexRow;
  readonly ucmd?: UcmdItem;
  readonly setting?: SettingsActionSpec;
  readonly coreActionId?: string;
  readonly convHit?: ConvSearchHit;
  readonly filePath?: string;
  readonly fileLine?: number;
  readonly auditHit?: AuditSearchHit;
  readonly trackerHit?: TrackerSearchHit;
}

export interface ConvSearchHit {
  readonly session_id: string;
  readonly session_label?: string;
  readonly session_status?: string;
  readonly workspace?: string;
  readonly entry_id: string;
  readonly kind: string;
  readonly ts?: string;
  readonly snippet: string;
  readonly bytes?: number;
  readonly truncated?: boolean;
  readonly title?: string;
}

export interface AuditSearchHit {
  readonly event_id: string;
  readonly kind: string;
  readonly field?: string;
  readonly line_no?: number;
  readonly line?: string;
  readonly call_id?: string;
  readonly parent_id?: string;
  readonly clipped?: boolean;
}

export interface MiniHarnessSelection {
  readonly harness: string;
  readonly provider?: string;
  readonly model?: string;
  readonly effort?: string;
}

export interface MiniHarnessOption {
  readonly harness: string;
  readonly label?: string;
  readonly available?: boolean;
  readonly reason?: string;
  readonly models?: readonly string[];
  readonly efforts?: readonly string[];
  readonly default_model?: string;
  readonly default_effort?: string;
}

export interface MiniChatUnavailable {
  readonly code: string;
  readonly harness?: string;
  readonly message: string;
}

export interface MiniChatState {
  readonly lead_reply_id: string;
  readonly mini_reply_id: string;
  readonly iframe_url: string;
  readonly active: boolean;
  readonly running: boolean;
  readonly explicit?: MiniHarnessSelection;
  readonly resolved?: MiniHarnessSelection;
  readonly available_harnesses?: readonly MiniHarnessOption[];
  readonly unavailable?: MiniChatUnavailable | null;
  readonly unsupported?: boolean;
}

export interface MiniChatHistoryMessage {
  readonly entry_id: string;
  readonly ts?: string;
  readonly kind: string;
  readonly preview: string;
  readonly bytes?: number;
  readonly truncated?: boolean;
  readonly direction?: string;
  readonly peer?: string;
  readonly title?: string;
}

export interface MiniChatHistoryResponse {
  readonly mini_reply_id: string;
  readonly messages: readonly MiniChatHistoryMessage[];
  readonly has_more: boolean;
}

export interface DigestSendResult {
  readonly ok: boolean;
  readonly to?: string;
  readonly sent_at?: string;
  readonly error?: string;
  readonly status?: number;
}

export type FetchLike = (input: string, init?: RequestInit) => Promise<Response>;

// Normalizes raw board rows so whiteboard panels are explicitly indexed as
// `board-panel` alongside topics, items, answers, and entries.
export function normalizeBoardRows(rawRows: readonly BoardIndexRow[]): BoardIndexRow[] {
  const out: BoardIndexRow[] = [];
  const seenPanels = new Set<string>();
  for (const row of rawRows) {
    if (!row || !row.kind) continue;
    out.push(row);
    if (
      row.kind === "board-entry" &&
      (row.entryKind === "panel" || Boolean(row.panel))
    ) {
      const panelKey = `${row.topic ?? ""}:${row.panel || row.entry || row.title}`;
      if (!seenPanels.has(panelKey)) {
        seenPanels.add(panelKey);
        out.push({
          group: 2,
          kind: "board-panel",
          topic: row.topic,
          entry: row.entry,
          panel: row.panel,
          entryKind: "panel",
          title: row.title,
          hint: row.hint,
          at: row.at,
        });
      }
    }
  }
  return out;
}

const BOARD_KINDS: ReadonlySet<string> = new Set([
  "board-topic", "board-panel", "board-item", "board-entry", "board-answer", "board-body",
]);

// Shared identity of local and daemon rows. Item, answer and panel `entry`
// values are seek anchors, so they never distinguish two rows.
export function boardRowIdentity(row: BoardIndexRow): string {
  if (row.kind === "board-body") {
    const target = row.entry ? `entry\n${row.entry}`
      : row.panel ? `panel\n${row.panel}` : "topic";
    return `${row.kind}\n${row.topic ?? ""}\n${target}`;
  }
  let target = row.topic;
  if (row.kind === "board-item" || row.kind === "board-answer") target = row.id;
  else if (row.kind === "board-panel") target = row.panel;
  else if (row.kind === "board-entry" || row.kind === "board-body") target = row.entry;
  return `${row.kind}\n${row.topic ?? ""}\n${target || row.title}`;
}

// Whole-board search via GET /s/<rid>/board/search. Every match is returned.
export async function queryBoardSearch(
  leadRid: string,
  mode: BoardSearchMode,
  query: string,
  fetchFn: FetchLike,
  signal?: AbortSignal,
): Promise<BoardSearchResult> {
  const url = `/s/${encodeURIComponent(leadRid)}/board/search?mode=${mode}&q=${encodeURIComponent(query)}`;
  const resp = await fetchFn(url, { credentials: "same-origin", cache: "no-store", signal });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  const data = (await resp.json()) as Partial<BoardSearchResult> | null;
  return {
    revision: Number(data?.revision) || 0,
    complete: data?.complete === true,
    results: Array.isArray(data?.results) ? data.results.filter((hit) => hit && BOARD_KINDS.has(hit.kind)) : [],
  };
}

export function boardHitToQuickMatch(hit: BoardSearchHit): RankedQuickMatch {
  return {
    id: boardRowIdentity(hit),
    kind: hit.kind as QuickMatchKind,
    title: hit.title,
    subtitle: hit.kind === "board-topic" ? hit.topic : hit.hint,
    updatedAt: hit.at,
    score: hit.score,
    indices: hit.indices ?? [],
    payload: hit,
  };
}

export function boardHitToResult(prefix: "@" | ":", hit: BoardSearchHit): CommandResultItem {
  const tag = hit.kind === "board-item" ? `(${hit.id})` : hit.entry || hit.panel || "";
  return {
    id: boardRowIdentity(hit),
    prefix,
    kind: hit.kind,
    title: hit.title,
    subtitle: hit.hint || hit.topic,
    badge: prefix === ":" ? tag : hit.kind.replace("board-", ""),
    score: hit.score,
    boardRow: hit,
  };
}

export function compareBoardResults(a: CommandResultItem, b: CommandResultItem): number {
  return (b.score ?? 0) - (a.score ?? 0) || (b.boardRow?.at ?? 0) - (a.boardRow?.at ?? 0);
}

export function buildQuickMatchCandidates(
  boardRows: readonly BoardIndexRow[],
  ucmds: readonly UcmdItem[],
  settings: readonly SettingsActionSpec[],
  coreActions: readonly CoreActionItem[],
): QuickMatchCandidate[] {
  const out: QuickMatchCandidate[] = [];
  for (const row of boardRows) {
    if (row.kind === "board-topic") {
      out.push({
        id: boardRowIdentity(row),
        kind: "board-topic",
        title: row.title,
        subtitle: row.topic,
        updatedAt: row.at,
        payload: row,
      });
    } else if (row.kind === "board-panel") {
      out.push({
        id: boardRowIdentity(row),
        kind: "board-panel",
        title: row.title,
        subtitle: row.hint,
        updatedAt: row.at,
        payload: row,
      });
    } else if (row.kind === "board-item") {
      out.push({
        id: boardRowIdentity(row),
        kind: "board-item",
        title: row.id ? `(${row.id}) ${row.title}` : row.title,
        subtitle: row.hint,
        searchText: row.id ? `${row.id} (${row.id}) ${row.title}` : row.title,
        updatedAt: row.at,
        payload: row,
      });
    } else if (row.kind === "board-entry" || row.kind === "board-answer" || row.kind === "board-body") {
      out.push({
        id: boardRowIdentity(row),
        kind: row.kind,
        title: row.title,
        subtitle: row.hint,
        searchText: `${(row.kind === "board-answer" ? row.id : row.entry || row.id) ?? ""} ${row.title}`,
        updatedAt: row.at,
        payload: row,
      });
    } else if (row.kind === "session") {
      out.push({
        id: `session:${row.href ?? row.title}`,
        kind: "session",
        title: row.title,
        subtitle: row.href,
        payload: row,
      });
    }
  }
  for (const cmd of ucmds) {
    out.push({
      id: `ucmd:${cmd.id}`,
      kind: "command",
      title: cmd.label || cmd.id,
      subtitle: cmd.description || cmd.line,
      searchText: `${cmd.label ?? ""} ${cmd.description ?? ""} ${cmd.line}`,
      payload: cmd,
    });
  }
  for (const act of coreActions) {
    out.push({
      id: `action:${act.id}`,
      kind: "command",
      title: act.title,
      subtitle: act.subtitle,
      searchText: `${act.title} ${act.subtitle ?? ""} ${act.keywords ?? ""}`,
      payload: act,
    });
  }
  for (const spec of settings) {
    out.push({
      id: `setting:${spec.key}`,
      kind: "setting",
      title: spec.label,
      subtitle: spec.key,
      searchText: `${spec.key} ${spec.label} ${spec.description ?? ""} ${spec.section}`,
      payload: spec,
    });
  }
  return out;
}

// Prefix `?`: localized 8-prefix cheat sheet.
export function queryHelpPrefix(
  query: string,
  tr: (key: string, ...args: string[]) => string,
): CommandResultItem[] {
  const q = String(query ?? "").trim();
  const rows: CommandResultItem[] = [];
  for (const meta of PREFIX_TABLE) {
    const title = tr(meta.labelKey);
    const subtitle = tr(meta.descKey);
    if (q) {
      const hit = fuzzyScore(`${meta.key} ${title} ${subtitle} ${meta.example}`, q);
      if (!hit) continue;
    }
    rows.push({
      id: `help:${meta.key}`,
      prefix: "?",
      kind: "help",
      title,
      subtitle,
      badge: meta.key,
      meta: meta.example,
      insertPrefix: meta.key,
    });
  }
  return rows;
}

// Prefix `>`: user commands + dashboard settings actions + core session actions.
export function queryCommandsPrefix(
  query: string,
  ucmds: readonly UcmdItem[],
  settings: readonly SettingsActionSpec[],
  coreActions: readonly CoreActionItem[],
): CommandResultItem[] {
  const q = String(query ?? "").trim();
  const results: CommandResultItem[] = [];

  for (const cmd of ucmds) {
    const label = cmd.label || cmd.id;
    const hit = q ? fuzzyScore(`${label} ${cmd.description ?? ""} ${cmd.line}`, q) : { score: 200, indices: [] };
    if (!hit) continue;
    results.push({
      id: `ucmd:${cmd.id}`,
      prefix: ">",
      kind: "ucmd",
      title: label,
      subtitle: cmd.description || cmd.line,
      badge: cmd.source === "agent" ? "agent" : "cmd",
      score: hit.score + 300,
      ucmd: cmd,
    });
  }

  for (const act of coreActions) {
    const hit = q ? fuzzyScore(`${act.title} ${act.subtitle ?? ""} ${act.keywords ?? ""}`, q) : { score: 150, indices: [] };
    if (!hit) continue;
    results.push({
      id: `core:${act.id}`,
      prefix: ">",
      kind: "core-action",
      title: act.title,
      subtitle: act.subtitle,
      badge: "action",
      score: hit.score + 200,
      coreActionId: act.id,
    });
  }

  for (const spec of settings) {
    const hit = q ? fuzzyScore(`${spec.label} ${spec.key} ${spec.description ?? ""} ${spec.section}`, q) : { score: 100, indices: [] };
    if (!hit) continue;
    results.push({
      id: `setting:${spec.key}`,
      prefix: ">",
      kind: "setting",
      title: spec.label,
      subtitle: spec.description || spec.key,
      badge: spec.section,
      meta: spec.key,
      score: hit.score + 100,
      setting: spec,
    });
  }

  results.sort((a, b) => (b.score ?? 0) - (a.score ?? 0));
  return results.slice(0, 40);
}

// Prefix `@` over local rows: the same ranking the daemon applies to the board.
export function queryBoardPrefix(
  query: string,
  boardRows: readonly BoardIndexRow[],
): CommandResultItem[] {
  const q = String(query ?? "").trim();
  const kindWeight: Record<string, number> = {
    "board-topic": 400,
    "board-panel": 300,
    "board-item": 220,
    "board-entry": 180,
    "board-answer": 140,
    "board-body": 100,
  };
  const results: CommandResultItem[] = [];
  for (const row of boardRows) {
    if (!BOARD_KINDS.has(row.kind)) continue;
    if (!q && (row.kind === "board-body" || row.kind === "board-answer")) continue;
    const text = row.id ? `(${row.id}) ${row.title}` : row.title;
    const hit = q ? fuzzyScore(`${text} ${row.hint ?? ""} ${row.topic ?? ""}`, q, row.kind === "board-body") : { score: 100, indices: [] };
    if (!hit) continue;
    results.push({
      id: boardRowIdentity(row),
      prefix: "@",
      kind: row.kind,
      title: row.id ? `(${row.id}) ${row.title}` : row.title,
      subtitle: row.hint || row.topic,
      badge: row.kind.replace("board-", ""),
      score: (kindWeight[row.kind] ?? 50) + hit.score,
      boardRow: row,
    });
  }
  return results.sort(compareBoardResults);
}

// Prefix `:` over local rows: item ID `(2541)`, entry `e7657` or panel `p1`.
export function queryJumpPrefix(
  query: string,
  boardRows: readonly BoardIndexRow[],
): CommandResultItem[] {
  const raw = String(query ?? "").trim().toLowerCase();
  const stripped = raw.replace(/^\(/, "").replace(/\)$/, "").trim();
  const bareDigits = stripped.replace(/^[ep]/, "");
  const results: CommandResultItem[] = [];

  for (const row of boardRows) {
    if (row.kind === "board-item" && row.id) {
      const id = row.id.toLowerCase();
      let score = 0;
      if (!stripped) score = 200;
      else if (id === stripped || id === bareDigits) score = 1000;
      else if (id.startsWith(stripped) || (bareDigits && id.startsWith(bareDigits))) score = 700;
      else if (bareDigits && id.includes(bareDigits)) score = 400;
      if (score <= 0) continue;
      results.push({
        id: boardRowIdentity(row),
        prefix: ":",
        kind: "board-item",
        title: `(${row.id}) ${row.title}`,
        subtitle: row.hint || row.topic,
        badge: `(${row.id})`,
        score,
        boardRow: row,
      });
    } else if ((row.kind === "board-entry" || row.kind === "board-panel") && (row.entry || row.panel)) {
      const entryId = (row.entry || row.panel || "").toLowerCase();
      const panelId = (row.panel || "").toLowerCase();
      const entryDigits = entryId.replace(/^[ep]/, "");
      let score = 0;
      if (!stripped) {
        if (row.kind === "board-panel") score = 120;
        else continue;
      } else if (entryId === stripped || (panelId && panelId === stripped) || (bareDigits && entryDigits === bareDigits)) {
        score = 950;
      } else if (entryId.startsWith(stripped) || (panelId && panelId.startsWith(stripped)) || (bareDigits && entryDigits.startsWith(bareDigits))) {
        score = 620;
      } else if (entryId.includes(stripped) || (bareDigits && entryDigits.includes(bareDigits))) {
        score = 320;
      }
      if (score <= 0) continue;
      const tag = row.entry || row.panel || "";
      results.push({
        id: boardRowIdentity(row),
        prefix: ":",
        kind: row.kind,
        title: row.title || tag,
        subtitle: row.hint || row.topic,
        badge: tag,
        score,
        boardRow: row,
      });
    }
  }

  return results.sort(compareBoardResults);
}

// Prefix `#`: global conversation FTS via GET /api/conv/search (excludes mini-assistant sessions).
export async function queryConvSearch(
  query: string,
  fetchFn: FetchLike,
  signal?: AbortSignal,
  limit = 20,
): Promise<{ items: CommandResultItem[]; truncated: boolean }> {
  const q = String(query ?? "").trim();
  if (!q) return { items: [], truncated: false };
  const url = `/api/conv/search?q=${encodeURIComponent(q)}&limit=${encodeURIComponent(String(limit))}`;
  const resp = await fetchFn(url, { credentials: "same-origin", cache: "no-store", signal });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  const data = (await resp.json()) as { hits?: ConvSearchHit[]; truncated?: boolean };
  const hits = Array.isArray(data?.hits) ? data.hits : [];
  return {
    truncated: Boolean(data?.truncated),
    items: hits.map((hit, idx) => ({
      id: `conv:${hit.session_id}:${hit.entry_id}:${idx}`,
      prefix: "#",
      kind: "conv",
      title: hit.session_label || hit.session_id,
      subtitle: hit.workspace || hit.session_status || "",
      snippet: hit.snippet || hit.title || "",
      badge: hit.kind || "msg",
      meta: hit.ts || "",
      convHit: hit,
    })),
  };
}

// Prefix `/`: workspace file paths via GET /s/<rid>/fs/find?q=.
export async function queryFileFind(
  leadRid: string,
  query: string,
  fetchFn: FetchLike,
  signal?: AbortSignal,
): Promise<CommandResultItem[]> {
  const q = String(query ?? "").trim();
  if (!leadRid || !q) return [];
  const url = `/s/${encodeURIComponent(leadRid)}/fs/find?q=${encodeURIComponent(q)}`;
  const resp = await fetchFn(url, { credentials: "same-origin", cache: "no-store", signal });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  const data = (await resp.json()) as { items?: Array<{ path: string; dir?: boolean }> };
  const items = Array.isArray(data?.items) ? data.items : [];
  return items
    .filter((it) => it && it.path && !it.dir)
    .slice(0, 40)
    .map((it) => {
      const slash = it.path.lastIndexOf("/");
      const base = slash >= 0 ? it.path.slice(slash + 1) : it.path;
      const dir = slash >= 0 ? it.path.slice(0, slash) : "";
      return {
        id: `file:${it.path}`,
        prefix: "/",
        kind: "file",
        title: base,
        subtitle: dir || it.path,
        badge: "file",
        filePath: it.path,
      };
    });
}

// Prefix `"`: workspace file content via GET /s/<rid>/fs/search?q=.
export async function queryFileContent(
  leadRid: string,
  query: string,
  fetchFn: FetchLike,
  signal?: AbortSignal,
): Promise<{ items: CommandResultItem[]; more: boolean }> {
  const q = String(query ?? "").trim();
  if (!leadRid || !q) return { items: [], more: false };
  const url = `/s/${encodeURIComponent(leadRid)}/fs/search?q=${encodeURIComponent(q)}`;
  const resp = await fetchFn(url, { credentials: "same-origin", cache: "no-store", signal });
  if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
  const data = (await resp.json()) as {
    files?: Array<{ path: string; matches?: Array<{ line: number; pre?: string; hit?: string; post?: string }> }>;
    more?: boolean;
  };
  const files = Array.isArray(data?.files) ? data.files : [];
  const items: CommandResultItem[] = [];
  for (const file of files) {
    if (!file || !file.path || !Array.isArray(file.matches)) continue;
    for (const m of file.matches) {
      if (items.length >= 40) break;
      const snippet = `${m.pre ?? ""}${m.hit ?? ""}${m.post ?? ""}`.trim();
      items.push({
        id: `content:${file.path}:${m.line}`,
        prefix: '"',
        kind: "content",
        title: `${file.path}:${m.line}`,
        snippet,
        badge: `L${m.line}`,
        filePath: file.path,
        fileLine: m.line,
      });
    }
    if (items.length >= 40) break;
  }
  return { items, more: Boolean(data?.more) };
}

export type TrackerSearchFn = (
  query: string,
  signal?: AbortSignal,
) => Promise<readonly TrackerSearchHit[]>;

// Prefix `!`: tracker items AND audit log search in parallel.
export async function queryTrackerAndAudit(
  leadRid: string,
  query: string,
  fetchFn: FetchLike,
  trackerSearch?: TrackerSearchFn | null,
  signal?: AbortSignal,
): Promise<CommandResultItem[]> {
  const q = String(query ?? "").trim();
  const tasks: Array<Promise<CommandResultItem[]>> = [];

  if (trackerSearch) {
    tasks.push(
      Promise.resolve()
        .then(() => trackerSearch(q, signal))
        .then((hits) =>
          (hits ?? []).slice(0, 25).map((h) => ({
            id: `tracker:${h.store}:${h.item}:${h.comment ?? ""}`,
            prefix: "!" as const,
            kind: "tracker",
            title: h.alias ? `#${h.alias} ${h.title}` : h.title,
            subtitle: [h.storeLabel || h.store, h.status].filter(Boolean).join(" · "),
            snippet: h.excerpt || "",
            badge: "tracker",
            trackerHit: h,
          })),
        )
        .catch(() => []),
    );
  }

  if (leadRid && q) {
    const url = `/s/${encodeURIComponent(leadRid)}/audit/search?q=${encodeURIComponent(q)}`;
    tasks.push(
      fetchFn(url, { credentials: "same-origin", cache: "no-store", signal })
        .then((r) => (r.ok ? r.json() : { hits: [] }))
        .then((data: { hits?: AuditSearchHit[] }) => {
          const hits = Array.isArray(data?.hits) ? data.hits : [];
          return hits.slice(0, 25).map((hit, idx) => ({
            id: `audit:${hit.event_id}:${hit.line_no ?? idx}`,
            prefix: "!" as const,
            kind: "audit",
            title: `${hit.kind}${hit.field ? ` · ${hit.field}` : ""}${hit.line_no ? `:${hit.line_no}` : ""}`,
            subtitle: hit.call_id || hit.event_id,
            snippet: hit.line || "",
            badge: "audit",
            auditHit: hit,
          }));
        })
        .catch(() => []),
    );
  }

  const settled = await Promise.all(tasks);
  return settled.flat();
}

export interface MiniChatClient {
  getState(leadRid: string, signal?: AbortSignal): Promise<MiniChatState>;
  ensure(leadRid: string): Promise<{ ok: boolean; state?: MiniChatState; unavailable?: MiniChatUnavailable; error?: string; status: number }>;
  send(leadRid: string, prompt: string): Promise<{ ok: boolean; state?: MiniChatState; unavailable?: MiniChatUnavailable; error?: string; status: number }>;
  stop(leadRid: string): Promise<{ ok: boolean; state?: MiniChatState; error?: string; status: number }>;
  reset(leadRid: string): Promise<{ ok: boolean; state?: MiniChatState; unavailable?: MiniChatUnavailable; error?: string; status: number }>;
  setHarness(leadRid: string, selection: MiniHarnessSelection): Promise<{ ok: boolean; state?: MiniChatState; unavailable?: MiniChatUnavailable; error?: string; status: number }>;
  getHistory(leadRid: string, signal?: AbortSignal): Promise<MiniChatHistoryResponse>;
  sendDigest(leadRid: string, content: string): Promise<DigestSendResult>;
}

async function safeJson(resp: Response): Promise<Record<string, unknown> | null> {
  try {
    return (await resp.json()) as Record<string, unknown>;
  } catch {
    return null;
  }
}

// The daemon's T0 wire contract supplies harness names. Keep the picker model
// normalized at this boundary for every state response, including mutations.
function miniStateFromWire(body: Record<string, unknown>): MiniChatState {
  const names = body.available_harnesses;
  return {
    ...body,
    available_harnesses: Array.isArray(names)
      ? names.map((value: string | MiniHarnessOption) => typeof value === "string" ? { harness: value, label: value } : value)
      : [],
  } as unknown as MiniChatState;
}

export function createMiniChatClient(fetchFn: FetchLike): MiniChatClient {
  function base(leadRid: string): string {
    return `/s/${encodeURIComponent(leadRid)}/mini-chat`;
  }

  function parseUnavailable(body: Record<string, unknown> | null, status: number): MiniChatUnavailable | undefined {
    if (!body) return undefined;
    const raw = body.unavailable as Record<string, unknown> | undefined;
    if (raw && typeof raw.message === "string") {
      return {
        code: typeof raw.code === "string" ? raw.code : "unavailable",
        harness: typeof raw.harness === "string" ? raw.harness : undefined,
        message: raw.message,
      };
    }
    if (status === 503 && typeof body.message === "string") {
      return {
        code: typeof body.code === "string" ? body.code : "unavailable",
        harness: typeof body.harness === "string" ? body.harness : undefined,
        message: body.message,
      };
    }
    return undefined;
  }

  async function postState(
    url: string,
    payload?: Record<string, unknown>,
  ): Promise<{ ok: boolean; state?: MiniChatState; unavailable?: MiniChatUnavailable; error?: string; status: number }> {
    let resp: Response;
    try {
      resp = await fetchFn(url, {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: payload ? { "Content-Type": "application/json" } : undefined,
        body: payload ? JSON.stringify(payload) : undefined,
      });
    } catch (err) {
      return { ok: false, error: err instanceof Error && err.message ? err.message : "", status: 0 };
    }
    const body = await safeJson(resp);
    if (resp.ok && body) {
      return { ok: true, state: miniStateFromWire(body), status: resp.status };
    }
    const unavailable = parseUnavailable(body, resp.status);
    const errText =
      unavailable?.message ||
      (body && typeof body.error === "string" ? body.error : "") ||
      (body && typeof body.message === "string" ? body.message : "") ||
      `HTTP ${resp.status}`;
    return { ok: false, unavailable, error: errText, status: resp.status };
  }

  return {
    async getState(leadRid: string, signal?: AbortSignal): Promise<MiniChatState> {
      const resp = await fetchFn(base(leadRid), { credentials: "same-origin", cache: "no-store", signal });
      if (resp.status === 404) {
        // T0 compatibility: older daemon lacks mini-chat routes; keep search fully functional.
        return {
          lead_reply_id: leadRid,
          mini_reply_id: "",
          iframe_url: "",
          active: false,
          running: false,
          unsupported: true,
        };
      }
      const body = await safeJson(resp);
      if (!resp.ok) {
        const unavailable = parseUnavailable(body, resp.status);
        return {
          lead_reply_id: leadRid,
          mini_reply_id: "",
          iframe_url: "",
          active: false,
          running: false,
          unavailable: unavailable ?? { code: "http_error", message: `HTTP ${resp.status}` },
        };
      }
      return (body ? miniStateFromWire(body) : null) ?? {
        lead_reply_id: leadRid,
        mini_reply_id: "",
        iframe_url: "",
        active: false,
        running: false,
      };
    },

    ensure(leadRid: string) {
      return postState(`${base(leadRid)}/ensure`);
    },

    send(leadRid: string, prompt: string) {
      return postState(`${base(leadRid)}/send`, { prompt });
    },

    stop(leadRid: string) {
      return postState(`${base(leadRid)}/stop`);
    },

    reset(leadRid: string) {
      return postState(`${base(leadRid)}/reset`);
    },

    setHarness(leadRid: string, selection: MiniHarnessSelection) {
      return postState(`${base(leadRid)}/harness`, {
        harness: selection.harness,
        provider: selection.provider ?? "",
        model: selection.model ?? "",
        effort: selection.effort ?? "",
      });
    },

    async getHistory(leadRid: string, signal?: AbortSignal): Promise<MiniChatHistoryResponse> {
      try {
        const resp = await fetchFn(`${base(leadRid)}/history`, { credentials: "same-origin", cache: "no-store", signal });
        if (!resp.ok) return { mini_reply_id: "", messages: [], has_more: false };
        const body = await safeJson(resp);
        return {
          mini_reply_id: typeof body?.mini_reply_id === "string" ? body.mini_reply_id : "",
          messages: Array.isArray(body?.messages) ? (body.messages as MiniChatHistoryMessage[]) : [],
          has_more: Boolean(body?.has_more),
        };
      } catch {
        return { mini_reply_id: "", messages: [], has_more: false };
      }
    },

    async sendDigest(leadRid: string, content: string): Promise<DigestSendResult> {
      let resp: Response;
      try {
        resp = await fetchFn(`${base(leadRid)}/digest`, {
          method: "POST",
          credentials: "same-origin",
          cache: "no-store",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ content }),
        });
      } catch (err) {
        return { ok: false, error: err instanceof Error && err.message ? err.message : "", status: 0 };
      }
      const body = await safeJson(resp);
      // Confirm ONLY after HTTP 200 AND explicit ok === true; never fake success.
      if (resp.status === 200 && body && body.ok === true) {
        return {
          ok: true,
          to: typeof body.to === "string" ? body.to : `id:${leadRid}`,
          sent_at: typeof body.sent_at === "string" ? body.sent_at : "",
          status: resp.status,
        };
      }
      const errMsg =
        (body && typeof body.error === "string" ? body.error : "") ||
        (body && typeof body.message === "string" ? body.message : "") ||
        `HTTP ${resp.status}`;
      return { ok: false, error: errMsg, status: resp.status };
    },
  };
}
