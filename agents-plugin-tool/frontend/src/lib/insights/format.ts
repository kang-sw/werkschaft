// Display formatting for the Insights page. Every formatter is pure; the
// locale only shapes digit grouping and dates. Units (K/M/B, s/m/h) follow
// the dashboard's compact numeric style in every language.

import type { Span, Translate } from "./types.ts";

export const DASH = "—";

// makeTranslate reads the page's inlined table (wsi18n.SubsetScript) and fills
// every {n} placeholder in one pass, as the daemon's wsT does; a missing key
// shows itself so a gap is visible rather than blank.
export function makeTranslate(table: Record<string, string>): Translate {
  return (key, ...args) => {
    const s = Object.prototype.hasOwnProperty.call(table, key) ? (table[key] ?? key) : key;
    return s.replace(/\{(\d+)\}/g, (m, i: string) => {
      const n = Number(i);
      return n < args.length ? String(args[n]) : m;
    });
  };
}

export interface Parts {
  v: string;
  u: string;
}

export interface Fmt {
  int(n: number): string;
  compact(n: number): Parts;
  compactText(n: number): string;
  pct(ratio: number): string;
  dur(ms: number): Parts;
  durText(ms: number): string;
  usd(v: number): string;
  day(iso: string): string;
  stamp(ms: number): string;
  date(ms: number): string;
  span(span: Span): string;
}

const UNITS: [number, string][] = [
  [1e12, "T"],
  [1e9, "B"],
  [1e6, "M"],
  [1e3, "K"],
];

export function createFormat(lang: string, timeZone?: string): Fmt {
  const intFmt = new Intl.NumberFormat(lang, { maximumFractionDigits: 0 });
  const oneFmt = new Intl.NumberFormat(lang, { minimumFractionDigits: 1, maximumFractionDigits: 1 });
  const twoFmt = new Intl.NumberFormat(lang, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  const zone = timeZone && validZone(timeZone) ? { timeZone } : {};
  const stampFmt = new Intl.DateTimeFormat(lang, { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", hour12: false, ...zone });
  const dateFmt = new Intl.DateTimeFormat(lang, { year: "numeric", month: "2-digit", day: "2-digit", ...zone });
  const fmt: Fmt = {
    int: (n) => intFmt.format(n),
    compact(n) {
      const a = Math.abs(n);
      for (const [base, u] of UNITS) {
        if (a >= base * 0.9995) {
          const x = n / base;
          return { v: Math.abs(x) >= 1000 ? intFmt.format(x) : oneFmt.format(x), u };
        }
      }
      return { v: intFmt.format(n), u: "" };
    },
    compactText(n) {
      const p = fmt.compact(n);
      return p.v + p.u;
    },
    pct(ratio) {
      const p = ratio * 100;
      if (p === 0) return "0%";
      return (Math.abs(p) < 10 ? twoFmt.format(p) : oneFmt.format(p)) + "%";
    },
    dur(ms) {
      const s = ms / 1000;
      if (s < 600) return { v: intFmt.format(Math.round(s)), u: "s" };
      if (s < 3 * 3600) return { v: oneFmt.format(s / 60), u: "m" };
      return { v: oneFmt.format(s / 3600), u: "h" };
    },
    durText(ms) {
      const p = fmt.dur(ms);
      return p.v + p.u;
    },
    usd(v) {
      if (v >= 100) return "$" + intFmt.format(v);
      return "$" + twoFmt.format(v);
    },
    day(iso) {
      const m = /^\d{4}-(\d{2})-(\d{2})$/.exec(iso);
      return m ? m[1] + "/" + m[2] : iso;
    },
    stamp: (ms) => stampFmt.format(ms),
    date: (ms) => dateFmt.format(ms),
    span(span) {
      if (span.since_ms === null || span.until_ms === null) return "";
      return fmt.date(span.since_ms) + " – " + fmt.date(Math.max(span.since_ms, span.until_ms - 1));
    },
  };
  return fmt;
}

function validZone(zone: string): boolean {
  try {
    new Intl.DateTimeFormat("en", { timeZone: zone });
    return true;
  } catch {
    return false;
  }
}

// ratio is a/b, or null when b is zero (no measurement, not 0%).
export function ratio(a: number, b: number): number | null {
  return b > 0 ? a / b : null;
}

export function harnessName(h: string): string {
  switch (h.toLowerCase()) {
    case "claude":
      return "Claude";
    case "codex":
      return "Codex";
    case "agy":
    case "antigravity":
      return "AGY";
    case "werk":
      return "Werk";
    case "gemini":
      return "Gemini";
    default:
      return h || DASH;
  }
}

export function harnessColor(h: string): string {
  switch (h.toLowerCase()) {
    case "claude":
      return "var(--wb-primary)";
    case "codex":
      return "var(--wb-ok)";
    case "agy":
    case "antigravity":
      return "var(--wb-hot)";
    case "werk":
      return "var(--d-ins-think)";
    default:
      return "var(--wb-muted-fg)";
  }
}

// tone classes a failure fraction: above 4% fails, above 3% warns.
export function tone(rate: number | null): string {
  if (rate === null) return "";
  if (rate > 0.04) return "d-ins-fail";
  if (rate > 0.03) return "d-ins-warn";
  return "";
}
