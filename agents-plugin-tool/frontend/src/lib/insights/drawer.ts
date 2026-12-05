// The generate drawer's state as plain values: what the next POST
// /api/insights/jobs carries, which sections a preset selects, and the size
// and file name the drawer previews. LLM generation is not offered in this
// version; every request carries llm:false.

import type { Preset, Range, Report } from "./types.ts";

export type Section = "01" | "03" | "05" | "snapshot";

export const SECTIONS: Section[] = ["01", "03", "05", "snapshot"];
export const PRESETS: Preset[] = ["personal_full", "shareable"];

// Personal Full keeps the frozen snapshot details; Shareable leaves them out.
export const PRESET_SECTIONS: Record<Preset, Section[]> = {
  personal_full: ["01", "03", "05", "snapshot"],
  shareable: ["01", "03", "05"],
};

export interface Drawer {
  open: boolean;
  range: Range;
  workspace: string;
  preset: Preset;
  sections: Section[];
  submitting: boolean;
  error: string;
}

export interface JobRequest {
  range: Range;
  workspace: string;
  preset: Preset;
  sections: Section[];
  llm: false;
}

// openDrawer starts from the Insights tab's range and the machine-wide scope.
export function openDrawer(range: Range): Drawer {
  return { open: true, range, workspace: "", preset: "personal_full", sections: PRESET_SECTIONS.personal_full.slice(), submitting: false, error: "" };
}

export function closedDrawer(range: Range): Drawer {
  return { ...openDrawer(range), open: false };
}

export function setPreset(d: Drawer, preset: Preset): Drawer {
  return { ...d, preset, sections: PRESET_SECTIONS[preset].slice(), error: "" };
}

// toggleSection keeps the sections in report order whatever the click order.
export function toggleSection(d: Drawer, section: Section, on: boolean): Drawer {
  const next = SECTIONS.filter((s) => (s === section ? on : d.sections.includes(s)));
  return { ...d, sections: next, error: "" };
}

export function canGenerate(d: Drawer): boolean {
  return d.open && !d.submitting && d.sections.length > 0;
}

export function jobRequest(d: Drawer): JobRequest {
  return { range: d.range, workspace: d.workspace, preset: d.preset, sections: d.sections.slice(), llm: false };
}

// Byte weights measured from static reports: the document chrome plus each
// section's typical share.
const BASE_BYTES = 7000;
const SECTION_BYTES: Record<Section, number> = { "01": 1500, "03": 2500, "05": 1200, snapshot: 2000 };

// estimateSize prefers the newest stored static report of the same preset,
// which carries this machine's real data shape; otherwise the weights.
export function estimateSize(d: Drawer, reports: Report[]): number {
  const same = reports.find((r) => !r.llm && r.preset === d.preset && r.size > 0);
  if (same && d.sections.length === PRESET_SECTIONS[d.preset].length) return same.size;
  return d.sections.reduce((n, s) => n + SECTION_BYTES[s], BASE_BYTES);
}

// fileName previews the download name: the server adds the report id
// (insights-<UTC date>-<id8>-<variant>.html).
export function fileName(d: Drawer, nowMs: number): string {
  const day = new Date(nowMs).toISOString().slice(0, 10);
  return "insights-" + day + "-…-" + (d.preset === "shareable" ? "shareable" : "full") + ".html";
}
