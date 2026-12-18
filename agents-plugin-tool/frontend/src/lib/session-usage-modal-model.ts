// Pure model of the session telemetry modal (session-usage-modal.ts): it reads
// GET /s/{id}/usage (session_usage_route.go) and derives what the modal paints
// for one range: response state, harness rows, KPI numbers, and spark bins.
// It never touches the DOM, so node --test exercises it directly.

export type SessionUsageRange = "all" | "5h" | "24h" | "7d";
export const SESSION_USAGE_RANGES: readonly SessionUsageRange[] = ["all", "5h", "24h", "7d"];

export const HOUR_MS = 3_600_000;

const COST_SOURCES = ["provider_actual", "pi_estimate", "pricing_catalog_estimate"] as const;
type CostSource = { usd: number; tokens: number; events?: number };
type CostSources = Partial<Record<typeof COST_SOURCES[number], CostSource>>;

export interface UsageTotals {
  costSources?: CostSources;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  turns: number;
  pricedUSD: number;
  pricedTokens: number;
  unpricedTokens: number;
  unmatchedModelRows: number;
}

export interface UsageModelTotals extends UsageTotals {
  model: string;
}

export interface SessionUsageRolling {
  startMs: number;
  endMs: number;
  totals: UsageTotals;
  models: UsageModelTotals[];
  activeSessions: number;
}

export interface SessionUsageHarness {
  harness: string;
  totalsAll: UsageTotals;
  modelsAll: UsageModelTotals[];
  rolling: Partial<Record<string, SessionUsageRolling>>;
}

/** One non-empty hour: [offset from hourlyStart, input, output, cacheRead, cacheWrite, turns]. */
export type HourlyRow = [number, number, number, number, number, number];

export interface SessionUsageMatrix {
  schemaVersion: number;
  scope: string;
  pricing: unknown;
  activeSessionsAll: number;
  activeSessionsRolling: Partial<Record<string, number>>;
  hourlyStart: number;
  hourlyCount?: number;
  hourly: HourlyRow[];
  harnesses: Partial<Record<string, SessionUsageHarness>>;
}

export interface SessionUsagePayload {
  schemaVersion: number;
  scope: string;
  rootReplyId: string;
  descendantCount: number;
  treeMatrix: SessionUsageMatrix;
}

export type SessionUsageState =
  | { kind: "loading" }
  | { kind: "unavailable" }
  | { kind: "error"; status: number | null }
  | { kind: "empty"; payload: SessionUsagePayload }
  | { kind: "data"; payload: SessionUsagePayload };

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

export function blankTotals(): UsageTotals {
  return { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, turns: 0, pricedUSD: 0, pricedTokens: 0, unpricedTokens: 0, unmatchedModelRows: 0 };
}

/** tokenSum is the row's token mass (the table's "total" column). */
export function tokenSum(t: Partial<UsageTotals> | undefined): number {
  if (!t) return 0;
  return (Number(t.input) || 0) + (Number(t.output) || 0) + (Number(t.cacheRead) || 0) + (Number(t.cacheWrite) || 0);
}

function sourcePresent(part: CostSource | undefined): part is CostSource {
  return !!part && (part.usd > 0 || part.tokens > 0 || (part.events ?? 0) > 0);
}

function hasPrice(t: UsageTotals): boolean {
  return t.pricedTokens > 0 || t.pricedUSD > 0 || COST_SOURCES.some(key => sourcePresent(t.costSources?.[key]));
}

export function addTotals(dst: UsageTotals, src: Partial<UsageTotals> | undefined): void {
  if (!src) return;
  dst.input += Number(src.input) || 0;
  dst.output += Number(src.output) || 0;
  dst.cacheRead += Number(src.cacheRead) || 0;
  dst.cacheWrite += Number(src.cacheWrite) || 0;
  dst.turns += Number(src.turns) || 0;
  const usd = Number(src.pricedUSD) || 0;
  const tokens = Number(src.pricedTokens) || 0;
  dst.pricedUSD += usd;
  dst.pricedTokens += tokens;
  dst.unpricedTokens += Math.max(Number(src.unpricedTokens) || 0, tokenSum(src) - tokens);
  dst.unmatchedModelRows += Number(src.unmatchedModelRows) || 0;
  // Older responses only priced tokens through the catalog. Fold the split
  // independently of the combined fields, including zero-token reports.
  const sources: CostSources = src.costSources ?? { pricing_catalog_estimate: { usd, tokens } };
  for (const key of COST_SOURCES) {
    const part = sources[key];
    if (!sourcePresent(part)) continue;
    const split = dst.costSources ??= {};
    const sum = split[key] ??= { usd: 0, tokens: 0, events: 0 };
    sum.usd += part.usd;
    sum.tokens += part.tokens;
    sum.events = (sum.events ?? 0) + (part.events ?? 0);
  }
}

/**
 * classifyResponse maps one fetch outcome to a modal state. status is null for
 * a network failure. A 404, or a body that is not session-tree telemetry, is
 * "unavailable": the modal never substitutes the global /rail/usage data.
 */
export function classifyResponse(status: number | null, body: unknown): SessionUsageState {
  if (status === 404) return { kind: "unavailable" };
  if (status === null || status < 200 || status > 299) return { kind: "error", status };
  if (!isRecord(body) || !isRecord(body["treeMatrix"])) return { kind: "error", status };
  const matrix = body["treeMatrix"];
  if (body["scope"] !== "session_tree" || matrix["scope"] !== "session_tree") return { kind: "unavailable" };
  const payload = body as unknown as SessionUsagePayload;
  if (!isRecord(matrix["harnesses"])) payload.treeMatrix.harnesses = {};
  if (!Array.isArray(matrix["hourly"])) payload.treeMatrix.hourly = [];
  const used = Object.values(payload.treeMatrix.harnesses).some((h) => {
    const totals = h?.totalsAll;
    return totals && (tokenSum(totals) > 0 || totals.turns > 0 || hasPrice(totals));
  });
  return used ? { kind: "data", payload } : { kind: "empty", payload };
}

/** harnessOrder lists known harnesses first (roster order), then any other key sorted. */
export function harnessOrder(payload: SessionUsagePayload, known: readonly string[]): string[] {
  const extra = Object.keys(payload.treeMatrix.harnesses).filter((id) => !known.includes(id)).sort();
  return [...known, ...extra];
}

export interface RangeRow {
  id: string;
  window: { totals: UsageTotals; models: UsageModelTotals[] };
}

export interface RangeView {
  rows: RangeRow[];
  totals: UsageTotals;
  active: number;
  roster: number;
}

/**
 * selectRange reads one range: "all" uses totalsAll/modelsAll and
 * activeSessionsAll, a rolling range its rolling[range] window and
 * activeSessionsRolling[range]. roster counts this session plus every
 * descendant, so active/roster reads "sessions that used tokens / tree size".
 */
export function selectRange(payload: SessionUsagePayload, range: SessionUsageRange, known: readonly string[]): RangeView {
  const m = payload.treeMatrix;
  const totals = blankTotals();
  const rows = harnessOrder(payload, known).map((id): RangeRow => {
    const h = m.harnesses[id];
    let window: RangeRow["window"];
    if (!h) window = { totals: blankTotals(), models: [] };
    else if (range === "all") window = { totals: h.totalsAll ?? blankTotals(), models: h.modelsAll ?? [] };
    else {
      const r = h.rolling?.[range];
      window = { totals: r?.totals ?? blankTotals(), models: r?.models ?? [] };
    }
    addTotals(totals, window.totals);
    return { id, window };
  });
  const active = range === "all" ? Number(m.activeSessionsAll) || 0 : Number(m.activeSessionsRolling?.[range]) || 0;
  return { rows, totals, active, roster: (Number(payload.descendantCount) || 0) + 1 };
}

/** cacheHitPercent is cacheRead / (cacheRead + cacheWrite + input) × 100, or null without input. */
export function cacheHitPercent(t: UsageTotals): number | null {
  const denom = t.cacheRead + t.cacheWrite + t.input;
  return denom > 0 ? (t.cacheRead / denom) * 100 : null;
}

/**
 * coveragePercent is the priced share of token mass, floored to 0.1 so a
 * partial coverage never reads 100%. Empty windows have no coverage.
 */
export function coveragePercent(t: UsageTotals): number | null {
  const count = t.pricedTokens + t.unpricedTokens;
  return count > 0 ? Math.floor((t.pricedTokens / count) * 1000) / 10 : null;
}

export interface RangeKpis {
  total: number;
  input: number;
  output: number;
  cacheHit: number | null;
  turns: number;
  active: number;
  roster: number;
  /** An explicit zero charge counts as priced even without tokens. */
  priced: boolean;
  pricedUSD: number;
  coverage: number | null;
}

export function rangeKpis(view: RangeView): RangeKpis {
  const t = view.totals;
  return {
    total: tokenSum(t), input: t.input, output: t.output, cacheHit: cacheHitPercent(t), turns: t.turns,
    active: view.active, roster: view.roster, priced: hasPrice(t), pricedUSD: t.pricedUSD, coverage: coveragePercent(t),
  };
}

export interface SparkBins {
  /** Token mass per bin, oldest first; the last bin holds the current hour. */
  values: number[];
  /** Start of each bin in epoch ms. */
  starts: number[];
  unit: "hour" | "day";
  /** Hours the bins cover (for the "all" label: session span). */
  spanHours: number;
}

/** gridHours is treeMatrix.hourlyCount, or the 35-day retention grid when a server omits it. */
export function gridHours(m: SessionUsageMatrix): number {
  const n = Number(m.hourlyCount);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 840;
}

/**
 * sparkBins bins treeMatrix.hourly for a range. 5H and 24H are hourly bins;
 * 7D is seven 24-hour bins ending at the current hour; "all" spans the oldest
 * retained hour to now, hourly up to a day and in 24-hour bins beyond.
 */
export function sparkBins(m: SessionUsageMatrix, range: SessionUsageRange): SparkBins {
  const count = gridHours(m);
  const rows = (m.hourly ?? []).filter((r) => Array.isArray(r) && r[0] >= 0 && r[0] < count);
  let spanHours: number;
  if (range === "5h") spanHours = 5;
  else if (range === "24h") spanHours = 24;
  else if (range === "7d") spanHours = 7 * 24;
  else spanHours = rows.length ? count - Math.min(...rows.map((r) => r[0])) : 1;
  spanHours = Math.max(1, Math.min(spanHours, count));
  const unit: SparkBins["unit"] = range === "7d" || (range === "all" && spanHours > 24) ? "day" : "hour";
  const width = unit === "day" ? 24 : 1;
  const bins = Math.ceil(spanHours / width);
  // Bins end at the current hour; the oldest may reach before the span start.
  const first = count - bins * width;
  const values = new Array<number>(bins).fill(0);
  for (const r of rows) {
    const index = Math.floor((r[0] - first) / width);
    if (index >= 0 && index < bins) values[index] = (values[index] ?? 0) + r[1] + r[2] + r[3] + r[4];
  }
  const starts = values.map((_, i) => m.hourlyStart + (first + i * width) * HOUR_MS);
  return { values, starts, unit, spanHours };
}
