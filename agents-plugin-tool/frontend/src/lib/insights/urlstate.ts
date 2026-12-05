// The page's addressable state: which tab is open, whether the generate
// drawer is open, and which report the viewer shows. It is accepted two
// ways, so a link can open the page in either shape:
//
//   /insights?tab=gallery&drawer=1        top-level query; the server forwards
//                                         these keys into the frame's src
//   /insights#tab=viewer&report=<id>      hash; the shell frames it in place
//
// The hash wins when it names any key. The frame then keeps its state in the
// hash only (formatUrlState), so the shell's address follows it.

import type { Tab } from "./types.ts";

export interface UrlState {
  tab: Tab;
  drawer: boolean;
  report: string;
}

export const REPORT_ID = /^[0-9a-f]{32}$/;
const KEYS = ["tab", "drawer", "report"];
const TAB_VALUES: Tab[] = ["insights", "gallery", "viewer"];

function names(q: URLSearchParams): boolean {
  return KEYS.some((k) => q.has(k));
}

function fromParams(q: URLSearchParams): UrlState {
  const tab = q.get("tab") ?? "";
  const report = q.get("report") ?? "";
  const s: UrlState = {
    tab: (TAB_VALUES as string[]).includes(tab) ? (tab as Tab) : "insights",
    drawer: q.get("drawer") === "1",
    report: REPORT_ID.test(report) ? report : "",
  };
  // The drawer lives in the gallery, and a report alone means the viewer.
  if (s.drawer) s.tab = "gallery";
  else if (s.report && !q.has("tab")) s.tab = "viewer";
  return s;
}

// parseUrlState reads location.search and location.hash; unknown or invalid
// values fall back to the Insights tab with nothing open.
export function parseUrlState(search: string, hash: string): UrlState {
  const fromHash = new URLSearchParams(hash.replace(/^#/, ""));
  if (names(fromHash)) return fromParams(fromHash);
  return fromParams(new URLSearchParams(search.replace(/^\?/, "")));
}

// formatUrlState is the hash for a state: "" for the default Insights tab,
// otherwise "#tab=…" plus drawer=1 (gallery) or report=<id> (viewer).
export function formatUrlState(s: UrlState): string {
  if (s.tab === "insights") return "";
  const q = new URLSearchParams({ tab: s.tab });
  if (s.tab === "gallery" && s.drawer) q.set("drawer", "1");
  if (s.tab === "viewer" && REPORT_ID.test(s.report)) q.set("report", s.report);
  return "#" + q.toString();
}

// stripUrlState drops the forwarded state keys from the frame's own query
// (keeping frame=1 and anything else), so the hash is the one source.
export function stripUrlState(search: string): string {
  const q = new URLSearchParams(search.replace(/^\?/, ""));
  for (const k of KEYS) q.delete(k);
  const rest = q.toString();
  return rest ? "?" + rest : "";
}
