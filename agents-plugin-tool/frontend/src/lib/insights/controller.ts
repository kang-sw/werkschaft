// The Insights page's input edges, kept pure so tests reach them without a
// browser: the overview query for a state, a delegated control's validated
// change, and a shell message the page acts on.

import { RANGES, ROLES, TABS } from "./view.ts";
import { PRESETS, TOGGLES } from "./drawer.ts";
import type { Toggle } from "./drawer.ts";
import { REPORT_ID } from "./urlstate.ts";
import type { Preset, Range, Role, Tab, Variant } from "./types.ts";

export function nextQuery(s: { range: Range; role: Role; workspace: string }): string {
  const q = new URLSearchParams({ range: s.range, role: s.role });
  if (s.workspace) q.set("workspace", s.workspace);
  return q.toString();
}

export type Change =
  | { kind: "tab"; tab: Tab }
  | { kind: "range"; range: Range }
  | { kind: "role"; role: Role }
  | { kind: "ws"; workspace: string }
  | { kind: "retry" }
  | { kind: "reports" }
  | { kind: "new" }
  | { kind: "drawer-close" }
  | { kind: "d-range"; range: Range }
  | { kind: "d-ws"; workspace: string }
  | { kind: "d-preset"; preset: Preset }
  | { kind: "d-sec"; section: Toggle; on: boolean }
  | { kind: "d-llm"; on: boolean }
  | { kind: "d-harness"; harness: string }
  | { kind: "generate" }
  | { kind: "open"; id: string }
  | { kind: "variant"; variant: Variant };

// parseControl maps a data-act / data-v pair to a change, or null for a value
// the page does not offer. A section checkbox sends "<section>:1" or ":0";
// the LLM switch sends the state it turns to, "1" or "0".
export function parseControl(act: string, value: string): Change | null {
  switch (act) {
    case "reports":
      return { kind: "reports" };
    case "new":
      return { kind: "new" };
    case "drawer-close":
      return { kind: "drawer-close" };
    case "generate":
      return { kind: "generate" };
    case "d-range":
      return (RANGES as string[]).includes(value) ? { kind: "d-range", range: value as Range } : null;
    case "d-ws":
      return { kind: "d-ws", workspace: value };
    case "d-preset":
      return (PRESETS as string[]).includes(value) ? { kind: "d-preset", preset: value as Preset } : null;
    case "d-sec": {
      const [section = "", on = ""] = value.split(":");
      return (TOGGLES as string[]).includes(section) && (on === "1" || on === "0") ? { kind: "d-sec", section: section as Toggle, on: on === "1" } : null;
    }
    case "d-llm":
      return value === "1" || value === "0" ? { kind: "d-llm", on: value === "1" } : null;
    case "d-harness":
      return /^[a-z0-9][a-z0-9._-]{0,63}$/.test(value) ? { kind: "d-harness", harness: value } : null;
    case "open":
      return REPORT_ID.test(value) ? { kind: "open", id: value } : null;
    case "variant":
      return value === "full" || value === "shareable" ? { kind: "variant", variant: value } : null;
    case "tab":
      return (TABS as string[]).includes(value) ? { kind: "tab", tab: value as Tab } : null;
    case "range":
      return (RANGES as string[]).includes(value) ? { kind: "range", range: value as Range } : null;
    case "role":
      return (ROLES as string[]).includes(value) ? { kind: "role", role: value as Role } : null;
    case "ws":
      return { kind: "ws", workspace: value };
    case "retry":
      return { kind: "retry" };
    default:
      return null;
  }
}

export type ShellMessage = { kind: "theme"; theme: string } | { kind: "rail"; width: number; collapsed: boolean } | { kind: "sync" };

// shellMessage reads the shell-to-frame kinds the page follows (shell.js
// KINDS theme / rail-layout, and sync, which the shell sends when it may have
// missed the frame's first messages); anything else, or a malformed field, is
// null.
export function shellMessage(data: unknown): ShellMessage | null {
  if (!data || typeof data !== "object") return null;
  const m = data as Record<string, unknown>;
  if (m.wsShell === "sync") return { kind: "sync" };
  if (m.wsShell === "theme" && (m.theme === "dark" || m.theme === "light")) return { kind: "theme", theme: m.theme };
  if (m.wsShell === "rail-layout" && typeof m.width === "number" && Number.isFinite(m.width) && typeof m.collapsed === "boolean") {
    return { kind: "rail", width: Math.max(0, Math.min(800, Math.round(m.width))), collapsed: m.collapsed };
  }
  return null;
}
