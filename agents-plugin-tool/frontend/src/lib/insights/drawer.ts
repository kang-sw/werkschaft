// The generate drawer's state as plain values: what the next POST
// /api/insights/jobs carries, which sections a preset selects, the LLM
// switch with the routing and token/time estimate the daemon offers (GET
// /api/insights/llm/options), and the size and file name the drawer
// previews. Tokens are spent only by the POST that a Generate press sends;
// reading the options never starts a call.

import type { LLMOptions, Preset, Range, Report } from "./types.ts";

export type Section = "01" | "02" | "03" | "04" | "05" | "06" | "07" | "08" | "snapshot";

// The sections in report order. The narrative ones need the LLM and toggle
// together as one drawer checkbox.
export const SECTIONS: Section[] = ["01", "02", "03", "04", "05", "06", "07", "08", "snapshot"];
export const NARRATIVE: Section[] = ["02", "04", "06", "07", "08"];
export const PRESETS: Preset[] = ["personal_full", "shareable"];

// A drawer checkbox: a static section, the frozen snapshot, or the
// narrative group.
export type Toggle = "01" | "03" | "05" | "snapshot" | "narrative";
export const TOGGLES: Toggle[] = ["01", "03", "05", "snapshot", "narrative"];

// Personal Full keeps every section, the frozen snapshot details and the LLM
// narrative; Shareable leaves the snapshot details out and starts with the
// LLM off (T12).
export const PRESET_SECTIONS: Record<Preset, Section[]> = {
  personal_full: SECTIONS.slice(),
  shareable: ["01", "03", "05"],
};
const PRESET_LLM: Record<Preset, boolean> = { personal_full: true, shareable: false };

export interface Drawer {
  open: boolean;
  range: Range;
  workspace: string;
  preset: Preset;
  sections: Section[];
  // llm is the switch as the user set it; it takes effect only while the
  // daemon offers a harness for the drawer's scope (llmOn).
  llm: boolean;
  harness: string; // "" = the offered default
  options: LLMOptions | null; // the last options answer, null on none or a failed one
  optionsFor: string; // the optionsKey that answer (or failure) is for; "" before any
  optionsError: string; // the failed answer's readable reason
  submitting: boolean;
  running: string; // the routing line of the running LLM job, "" for a static one
  error: string;
}

export interface JobRequest {
  range: Range;
  workspace: string;
  preset: Preset;
  sections: Section[];
  llm: boolean;
  harness?: string;
}

// openDrawer starts from the Insights tab's range and the machine-wide scope.
export function openDrawer(range: Range): Drawer {
  return {
    open: true, range, workspace: "", preset: "personal_full", sections: PRESET_SECTIONS.personal_full.slice(),
    llm: PRESET_LLM.personal_full, harness: "", options: null, optionsFor: "", optionsError: "",
    submitting: false, running: "", error: "",
  };
}

export function closedDrawer(range: Range): Drawer {
  return { ...openDrawer(range), open: false };
}

export function setPreset(d: Drawer, preset: Preset): Drawer {
  return { ...d, preset, sections: PRESET_SECTIONS[preset].slice(), llm: PRESET_LLM[preset], error: "" };
}

// toggleSection keeps the sections in report order whatever the click order;
// "narrative" switches the whole LLM group.
export function toggleSection(d: Drawer, toggle: Toggle, on: boolean): Drawer {
  const group: Section[] = toggle === "narrative" ? NARRATIVE : [toggle];
  const next = SECTIONS.filter((s) => (group.includes(s) ? on : d.sections.includes(s)));
  return { ...d, sections: next, error: "" };
}

export function hasToggle(d: Drawer, toggle: Toggle): boolean {
  return toggle === "narrative" ? NARRATIVE.some((s) => d.sections.includes(s)) : d.sections.includes(toggle);
}

// setLLM flips the switch. Turning it on with no narrative section selected
// selects them, since the narrative is what the switch is for.
export function setLLM(d: Drawer, on: boolean): Drawer {
  const sections = on && !hasToggle(d, "narrative") ? toggleSection(d, "narrative", true).sections : d.sections;
  return { ...d, llm: on, sections, error: "" };
}

// ---------- LLM options ----------

// optionsKey names the scope an options answer estimates: the evidence pack
// depends on the range and the workspace.
export function optionsKey(d: Pick<Drawer, "range" | "workspace">): string {
  return d.range + "\n" + d.workspace;
}

export function optionsQuery(d: Pick<Drawer, "range" | "workspace">): string {
  const q = new URLSearchParams({ range: d.range });
  if (d.workspace) q.set("workspace", d.workspace);
  return q.toString();
}

// needsOptions: the drawer is open and holds no answer for its scope.
export function needsOptions(d: Drawer): boolean {
  return d.open && d.optionsFor !== optionsKey(d);
}

// withOptions stores an answer for key; a stale one (the user moved the
// range or workspace since) is dropped.
export function withOptions(d: Drawer, key: string, options: LLMOptions | null, error: string): Drawer {
  if (key !== optionsKey(d)) return d;
  return { ...d, options, optionsFor: key, optionsError: options ? "" : error };
}

export function optionsReady(d: Drawer): boolean {
  return d.optionsFor === optionsKey(d);
}

export function llmAvailable(d: Drawer): boolean {
  return optionsReady(d) && d.options !== null && d.options.harnesses.length > 0;
}

export function llmOn(d: Drawer): boolean {
  return d.llm && llmAvailable(d);
}

// harnessOf is the harness a job would use: the user's pick while it is
// still offered, else the daemon's default.
export function harnessOf(d: Drawer): string {
  const offered = d.options?.harnesses ?? [];
  if (d.harness && offered.some((x) => x.id === d.harness)) return d.harness;
  return d.options?.default || offered[0]?.id || "";
}

export function requestSections(d: Drawer): Section[] {
  const on = llmOn(d);
  return d.sections.filter((s) => on || !NARRATIVE.includes(s));
}

// canGenerate: with the LLM switch on, Generate waits for the options answer
// for this scope, so the estimate is on screen before any token is spent.
export function canGenerate(d: Drawer): boolean {
  return d.open && !d.submitting && requestSections(d).length > 0 && (!d.llm || optionsReady(d));
}

export function jobRequest(d: Drawer): JobRequest {
  const req: JobRequest = { range: d.range, workspace: d.workspace, preset: d.preset, sections: requestSections(d), llm: llmOn(d) };
  if (req.llm) req.harness = harnessOf(d);
  return req;
}

// Byte weights measured from reports: the document chrome plus each
// section's typical share.
const BASE_BYTES = 7000;
const SECTION_BYTES: Record<Section, number> = {
  "01": 1500, "02": 1800, "03": 2500, "04": 2200, "05": 1200, "06": 2600, "07": 1200, "08": 700, snapshot: 2000,
};

// estimateSize prefers the newest stored report of the same preset and kind,
// which carries this machine's real data shape; otherwise the weights.
export function estimateSize(d: Drawer, reports: Report[]): number {
  const llm = llmOn(d);
  const sections = requestSections(d);
  const full = PRESET_SECTIONS[d.preset].filter((s) => llm || !NARRATIVE.includes(s));
  const same = reports.find((r) => r.llm === llm && r.preset === d.preset && r.size > 0);
  if (same && sections.length === full.length) return same.size;
  return sections.reduce((n, s) => n + SECTION_BYTES[s], BASE_BYTES);
}

// fileName previews the download name: the server adds the report id
// (insights-<UTC date>-<id8>-<variant>.html).
export function fileName(d: Drawer, nowMs: number): string {
  const day = new Date(nowMs).toISOString().slice(0, 10);
  return "insights-" + day + "-…-" + (d.preset === "shareable" ? "shareable" : "full") + ".html";
}
