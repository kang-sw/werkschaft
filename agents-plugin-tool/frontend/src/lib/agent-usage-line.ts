// One-line cumulative usage summary shared by the Agent Tree HUD card and the
// Overview inspector: "↑ 12.3K / ↓ 4.1K · Cache 71% · ~$0.42".

/** The server's agentUsageSummary (session_usage_projection.go). */
export interface AgentUsage {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  cacheHitPct: number;
  usd: number;
  /** True only when every token of the summary was priced. */
  priced: boolean;
}

/** Validates a wire usage object; anything malformed reads as absent. */
export function parseAgentUsage(raw: unknown): AgentUsage | null {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : 0);
  return { input: num(r.input), output: num(r.output), cacheRead: num(r.cacheRead), cacheWrite: num(r.cacheWrite),
    cacheHitPct: num(r.cacheHitPct), usd: num(r.usd), priced: r.priced === true };
}

export type UsageTranslate = (key: string, ...args: (string | number)[]) => string;

export interface UsageLine {
  tokens: string;
  cache: string;
  usd: string;
  title: string;
}

const DASH = "—";

/** Compact token count; same rounding as the telemetry matrix (1.2K, 12K, 1.2M). */
export function compactTokens(n: number): string {
  const v = Math.round(Number(n) || 0);
  if (v <= 0) return "0";
  if (v < 1000) return String(v);
  const scale = (x: number) => (x >= 100 ? String(Math.round(x)) : x.toFixed(1).replace(/\.0$/, ""));
  if (v < 999500) return scale(v / 1000) + "K";
  if (v < 999500000) return scale(v / 1e6) + "M";
  return scale(v / 1e9) + "B";
}

/** USD estimate: partial coverage gets a "+" suffix and nothing priced reads as a dash, never $0.00. */
export function usageUsd(u: AgentUsage): string {
  const mass = u.input + u.output + u.cacheRead + u.cacheWrite;
  if (mass <= 0 || !(u.usd > 0)) return u.priced && mass > 0 ? "~$0.00" : DASH;
  const body = u.usd < 0.01 ? "<$0.01" : "~$" + u.usd.toFixed(2);
  return u.priced ? body : body + "+";
}

/** The line's text parts; a missing usage yields the stable dash placeholders. */
export function usageLine(u: AgentUsage | null | undefined, t: UsageTranslate): UsageLine {
  if (!u) {
    return { tokens: "↑ " + DASH + " / ↓ " + DASH, cache: t("js.agentusage.cache_none"), usd: DASH, title: t("js.agentusage.none") };
  }
  const denom = u.input + u.cacheRead + u.cacheWrite;
  const known = u.cacheHitPct > 0 || denom > 0;
  return {
    tokens: "↑ " + compactTokens(u.input) + " / ↓ " + compactTokens(u.output),
    cache: known ? t("js.agentusage.cache", Math.round(u.cacheHitPct)) : t("js.agentusage.cache_none"),
    usd: usageUsd(u),
    title: t("js.agentusage.title", u.input.toLocaleString(), u.output.toLocaleString(), u.cacheRead.toLocaleString(), u.cacheWrite.toLocaleString())
      + (u.priced ? "" : " · " + t("js.agentusage.partial")),
  };
}

/** Builds the nowrap one-line element; `cls` is the host surface's own class. */
export function usageLineElement(doc: Document, cls: string, u: AgentUsage | null | undefined, t: UsageTranslate): HTMLElement {
  const m = usageLine(u, t);
  const row = doc.createElement("div");
  row.className = "agent-usage-line " + cls;
  row.title = m.title;
  for (const [i, text] of [m.tokens, m.cache, m.usd].entries()) {
    if (i) row.appendChild(doc.createTextNode(" · "));
    const span = doc.createElement("span");
    span.className = "usg-" + ["tokens", "cache", "cost"][i];
    span.textContent = text;
    row.appendChild(span);
  }
  return row;
}
