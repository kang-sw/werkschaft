// Rail history Load More contract (ticket 261212 Phase 2).
//
// Mirrors internal/wsdashboard/rail_history_contract.go; change both sides
// together. The server owns cursor encoding: the client treats `next` as an
// opaque token and never constructs or parses it.

export const RAIL_HISTORY_PATH = "/rail/history";
export const RAIL_HISTORY_DEFAULT_LIMIT = 50;
export const RAIL_HISTORY_MAX_LIMIT = 200;
/** Client-side residency cap for resident history rows (page-unit eviction). */
export const RAIL_HISTORY_RESIDENCY_CAP = 200;
/** Residency-ledger surface and item-key prefix for history pages. */
export const RAIL_HISTORY_LEDGER_SURFACE = "other";
export const RAIL_HISTORY_LEDGER_PREFIX = "rail-history/";

export type RailHistoryState = "ok" | "indexing";
export type RailHistoryLocation = "archive" | "pending-hot" | "conflict" | "hot";

export interface RailHistoryRow {
  readonly id: string;
  readonly bucket?: string;
  readonly activity_ms?: number;
  readonly location: RailHistoryLocation;
  readonly seq: number;
  /** Server-rendered `rhrow` markup; absent for location "hot" removal signals. */
  readonly html?: string;
}

/** Keyset position of the last raw catalog row a page scanned. */
export interface RailHistoryBoundary {
  readonly id: string;
  readonly bucket: string;
  readonly activity_ms: number;
  readonly seq?: number;
}

/** `GET /rail/history?cursor=<token>&limit=<n>` (empty cursor = first page). */
export interface RailHistoryPage {
  readonly state: RailHistoryState;
  readonly rows: readonly RailHistoryRow[];
  /** Opaque keyset token for the following page; "" when exhausted or indexing. */
  readonly next: string;
  readonly exhausted: boolean;
  /** Archive high-water observed while serving; seeds since-mode catch-up. */
  readonly seq: number;
  /**
   * Last raw catalog row scanned, which may lie past `rows.at(-1)` when
   * pending-hot rows were filtered. Absent when the catalog returned no rows
   * or from older servers; clients then fall back to `rows.at(-1)`.
   */
  readonly end?: RailHistoryBoundary;
}

/** `GET /rail/history?since=<seq>&limit=<n>`: rows with archive_seq > since. */
export interface RailHistorySince {
  readonly state: RailHistoryState;
  readonly rows: readonly RailHistoryRow[];
  readonly more: boolean;
  /** Last covered archive_seq (the request's since when no row was returned). */
  readonly seq: number;
}

/** 400 body for a malformed/wrong-version cursor or invalid limit/since. */
export interface RailHistoryError {
  readonly error: string;
}

/** DOM hooks shared by the dashboard templates and the client controller. */
export const RAIL_HISTORY_DOM = {
  /** Client-owned overlay panel, sibling of #r-rail inside aside#rail. */
  panelId: "rail-history",
  panelClass: "rhist",
  /** Toggle button inside the r-rail `.rhd` header. */
  toggleAttr: "data-rail-history-toggle",
  /**
   * Tiny SSE region (`#r-rhseq`, sibling of `#r-rail`) whose only child is
   * `<span hidden data-archive-seq="N">`, carrying the in-memory archive
   * high-water. It is deliberately NOT part of the r-rail shell: a shell change
   * makes keyed rail-rows fall back to a full rail region swap.
   */
  seqRegionId: "r-rhseq",
  archiveSeqAttr: "data-archive-seq",
  /** Panel internals (static shell markup, client-owned contents). */
  closeAttr: "data-rail-history-close",
  listAttr: "data-rail-history-list",
  moreAttr: "data-rail-history-more",
  statusAttr: "data-rail-history-status",
  /** Server-rendered row root class and data attributes. */
  rowClass: "rhs",
  rowIdAttr: "data-rid",
  rowLocationAttr: "data-hist-loc",
  rowBucketAttr: "data-bucket",
  rowActivityAttr: "data-act",
} as const;

export function railHistoryPageURL(cursor: string, limit: number = RAIL_HISTORY_DEFAULT_LIMIT): string {
  const q = new URLSearchParams();
  if (cursor) q.set("cursor", cursor);
  q.set("limit", String(limit));
  return `${RAIL_HISTORY_PATH}?${q.toString()}`;
}

export function railHistorySinceURL(since: number, limit: number = RAIL_HISTORY_DEFAULT_LIMIT): string {
  const q = new URLSearchParams();
  q.set("since", String(Math.max(0, Math.trunc(since))));
  q.set("limit", String(limit));
  return `${RAIL_HISTORY_PATH}?${q.toString()}`;
}
