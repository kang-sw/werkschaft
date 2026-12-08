export interface AlertCommand {
  revision: number;
  label: string;
  line: string;
  cwd: string;
  description: string;
  status: string;
  exec_id: string;
  exit_code?: number;
  error: string;
  available: boolean;
}
export function normalizeAlertCommand(raw: unknown): AlertCommand | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const o = raw as Record<string, unknown>;
  if (typeof o.line !== "string" || typeof o.label !== "string") return undefined;
  const str = (key: string): string => typeof o[key] === "string" ? o[key] : "";
  return { revision: typeof o.revision === "number" && Number.isSafeInteger(o.revision) && o.revision >= 0 ? o.revision : 0,
    label: o.label, line: o.line, cwd: str("cwd"), description: str("description"),
    status: str("status") || "pending", exec_id: str("exec_id"), error: str("error"), available: o.available === true,
    ...(typeof o.exit_code === "number" ? { exit_code: o.exit_code } : {}) };
}
export function commandStatus(c: AlertCommand): string {
  return c.status === "pending" && !c.available ? "unavailable" : c.status;
}
export function canRunCommand(c: AlertCommand): boolean { return c.status === "pending" && c.available; }

export type HoldApi = {
  attach(el: HTMLElement, opts: { mode: string; duration: number; onConfirm: () => void }): { destroy(): void };
};

// The shared hold control owns pointer, keyboard and cancellation semantics.
// Missing control fails closed: an ordinary click is never an approval.
export function attachCommandHold(doc: Document, item: HTMLElement, run: () => void): (() => void) | undefined {
  const button = item.querySelector<HTMLElement>(".d-ualert-play");
  if (!button) return undefined;
  const api = (doc.defaultView as unknown as { WsHoldConfirm?: HoldApi } | null)?.WsHoldConfirm;
  if (!api) { (button as HTMLButtonElement).disabled = true; return undefined; }
  const hold = api.attach(button, { mode: "bar", duration: 1000, onConfirm: run });
  return () => hold.destroy();
}

export function commandStatusText(c: AlertCommand, t: (key: string) => string): string {
  switch (commandStatus(c)) {
    case "pending": return t("js.alert.command.pending");
    case "running": return t("js.alert.command.running");
    case "succeeded": return t("js.alert.command.succeeded");
    case "failed": return t("js.alert.command.failed");
    case "lost": return t("js.alert.command.lost");
    case "expired": return t("js.alert.command.expired");
    default: return t("js.alert.command.unavailable");
  }
}
