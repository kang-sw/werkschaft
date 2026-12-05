// The Insights page's input edges, kept pure so tests reach them without a
// browser: the overview query for a state, a delegated control's validated
// change, and a shell message the page acts on.

import { RANGES, ROLES, TABS } from "./view.ts";
import type { Range, Role, Tab } from "./types.ts";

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
  | { kind: "retry" };

// parseControl maps a data-act / data-v pair to a change, or null for a value
// the page does not offer.
export function parseControl(act: string, value: string): Change | null {
  switch (act) {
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

export type ShellMessage = { kind: "theme"; theme: string } | { kind: "rail"; width: number; collapsed: boolean };

// shellMessage reads the two shell-to-frame kinds the page follows (shell.js
// KINDS theme / rail-layout); anything else, or a malformed field, is null.
export function shellMessage(data: unknown): ShellMessage | null {
  if (!data || typeof data !== "object") return null;
  const m = data as Record<string, unknown>;
  if (m.wsShell === "theme" && (m.theme === "dark" || m.theme === "light")) return { kind: "theme", theme: m.theme };
  if (m.wsShell === "rail-layout" && typeof m.width === "number" && Number.isFinite(m.width) && typeof m.collapsed === "boolean") {
    return { kind: "rail", width: Math.max(0, Math.min(800, Math.round(m.width))), collapsed: m.collapsed };
  }
  return null;
}
