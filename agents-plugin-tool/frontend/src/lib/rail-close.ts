// One operation per dashboard document. The rail is streamed and can be
// replaced while the modal is open. Only the server plan describes the cascade.
interface CloseNode {
  id: string;
  label: string;
  state: string;
}

export interface ClosePreview {
  complete: boolean;
  token: string;
  target: CloseNode;
  affected: CloseNode[];
  excluded: CloseNode[];
}

export interface CloseOutcome {
  closed: string[];
  failed: string[];
  unattempted: string[];
  pre_cascade_failure: boolean;
  stale: boolean;
}

export interface RailCloseHooks {
  // Check current admission both before preview and just before the write.
  guard(id: string): boolean;
  // Only the outcome's confirmed IDs are eligible for local suppression.
  markClosed(ids: string[]): void;
  // Reconcile the current session and streamed rail, even on transport error.
  refresh(): void | Promise<void>;
  t(key: string, ...args: (string | number)[]): string;
  toast(lines: string[], ok: boolean): void;
  // Resolve the opener by reply ID after a rail swap, or a safe fallback.
  refind(id: string): HTMLElement | null;
}

declare global {
  interface Window {
    WsRailClose?: {
      request(id: string, opener: HTMLElement | null, hooks: RailCloseHooks): Promise<void>;
    };
    wsConfirm(message: string, options?: {
      body?: HTMLElement;
      opener?: HTMLElement | null;
      accept?: string | null;
      cancel?: string;
      tone?: "primary" | "danger";
      backdropClose?: boolean;
    }): Promise<boolean>;
  }
}

type CloseState =
  "archived" | "parked" | "handed_off" | "compacting" | "holding" |
  "permission" | "running" | "idle" | "closed";

type Group = "target" | "affected" | "excluded" | "failed" | "unattempted" | "closed";

const stateKeys: Readonly<Record<CloseState, string>> = {
  archived: "js.rail.close.state.archived",
  parked: "js.rail.close.state.parked",
  handed_off: "js.rail.close.state.handed_off",
  compacting: "js.rail.close.state.compacting",
  holding: "js.rail.close.state.holding",
  permission: "js.rail.close.state.permission",
  running: "js.rail.close.state.running",
  idle: "js.rail.close.state.idle",
  closed: "js.rail.close.state.closed",
};

const groupKeys: Readonly<Record<Group, string>> = {
  target: "js.rail.close.target",
  affected: "js.rail.close.affected",
  excluded: "js.rail.close.excluded",
  failed: "js.rail.close.failed",
  unattempted: "js.rail.close.unattempted",
  closed: "js.rail.close.closed",
};

// Own-property lookup keeps prototype names out of the preview validator.
function stateKey(state: string): string | undefined {
  return Object.hasOwn(stateKeys, state) ? stateKeys[state as CloseState] : undefined;
}

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function validID(id: unknown): id is string {
  return typeof id === "string" && id !== "" && id.trim() === id && id !== "." && id !== "..";
}

export function isClosePreview(value: unknown, id: string): value is ClosePreview {
  if (!record(value) || value.complete !== true || typeof value.token !== "string" ||
      !value.token || /[^\x21-\x7e]|,/.test(value.token) ||
      !record(value.target) || value.target.id !== id ||
      !Array.isArray(value.affected) || !Array.isArray(value.excluded)) return false;

  const seen = new Set<string>();
  function unique(node: unknown, excluded: boolean): boolean {
    if (!record(node) || !validID(node.id) || seen.has(node.id) ||
        typeof node.label !== "string" || !node.label.trim() ||
        typeof node.state !== "string" || stateKey(node.state) === undefined ||
        (!excluded && (node.state === "closed" || node.state === "handed_off"))) return false;
    seen.add(node.id);
    return true;
  }
  if (!unique(value.target, false)) return false;
  for (const node of value.affected) if (!unique(node, false)) return false;
  for (const node of value.excluded) if (!unique(node, true)) return false;
  return true;
}

export function isCloseOutcome(value: unknown, preview: ClosePreview): value is CloseOutcome {
  if (!record(value) || typeof value.stale !== "boolean" ||
      typeof value.pre_cascade_failure !== "boolean" || !Array.isArray(value.closed) ||
      !Array.isArray(value.failed) || !Array.isArray(value.unattempted)) return false;
  if (value.stale && (value.pre_cascade_failure || value.closed.length || value.failed.length)) return false;
  // A mini can already have closed or failed before the target cascade starts.
  if (value.pre_cascade_failure && !value.unattempted.includes(preview.target.id)) return false;
  const remaining = new Set(preview.affected.map(node => node.id));
  remaining.add(preview.target.id);
  for (const ids of [value.closed, value.failed, value.unattempted]) {
    for (const id of ids) if (!remaining.delete(id)) return false;
  }
  return remaining.size === 0;
}

function dialogBody(
  doc: Document, t: RailCloseHooks["t"], plan: ClosePreview,
  outcome?: CloseOutcome, error?: string,
): HTMLElement {
  const body = doc.createElement("div");
  body.className = "rail-close";
  body.tabIndex = 0;
  body.setAttribute("role", "region");
  body.setAttribute("aria-labelledby", "ws-confirm-message");

  function note(text: string): void {
    const p = body.appendChild(doc.createElement("p"));
    p.className = "rdnote bad";
    p.textContent = text;
  }

  function group(key: Group, nodes: CloseNode[]): void {
    if (!nodes.length) return;
    const section = body.appendChild(doc.createElement("section"));
    section.setAttribute("data-group", key);
    section.appendChild(doc.createElement("h3")).textContent = t(groupKeys[key]);
    const list = section.appendChild(doc.createElement(key === "affected" ? "ol" : "ul"));
    for (const node of nodes) {
      const item = list.appendChild(doc.createElement("li"));
      item.setAttribute("data-rid", node.id);
      item.appendChild(doc.createElement("bdi")).textContent = node.label;
      item.appendChild(doc.createElement("code")).textContent = node.id;
      // The preview's live state is no longer current after a close attempt.
      if (!outcome) {
        item.appendChild(doc.createElement("span")).textContent =
          t(stateKey(node.state) ?? node.state);
      }
    }
  }

  if (!outcome) {
    note(t("js.rail.close.effects"));
    group("target", [plan.target]);
    group("affected", plan.affected);
    group("excluded", plan.excluded);
  } else {
    if (outcome.pre_cascade_failure) note(t("js.rail.close.pre_cascade"));
    if (error) note(error);
    const nodes = new Map(plan.affected.map(node => [node.id, node]));
    nodes.set(plan.target.id, plan.target);
    for (const key of ["failed", "unattempted", "closed"] as const) {
      group(key, outcome[key].map(id => nodes.get(id)!));
    }
  }
  return body;
}

async function post(
  win: Window, id: string,
  ...[action, token]: ["close-preview"] | ["close" | "close-outcome", string]
) {
  const headers: Record<string, string> = { "Content-Type": "application/json" };
  // Missing the header on close would opt into the unguarded legacy route.
  if (action !== "close-preview") headers["X-WS-Close-Plan"] = token;
  try {
    const response = await win.fetch("/agents/" + encodeURIComponent(id) + "/" + action, {
      method: "POST", mode: "same-origin", credentials: "same-origin", cache: "no-store",
      redirect: "error", headers, body: "{}", signal: AbortSignal.timeout(action === "close" ? 120_000 : 20_000),
    });
    if (response.status !== 200) {
      return { data: null, error: action === "close" ? (await response.text()).trim() : "" };
    }
    const data: unknown = action === "close" ? null : await response.json();
    return { data, error: "" };
  } catch {
    return { data: null, error: "" };
  }
}

async function submit(win: Window, plan: ClosePreview, opener: HTMLElement | null, hooks: RailCloseHooks) {
  const { t } = hooks;
  const { id, label } = plan.target;
  // The legacy close response cannot identify failed descendants, even on
  // HTTP 200. Query the same plan exactly once, including after a lost reply.
  const { error } = await post(win, id, "close", plan.token);
  const { data } = await post(win, id, "close-outcome", plan.token);
  const outcome = isCloseOutcome(data, plan) ? data : null;
  let refreshFailed = false;
  try {
    if (outcome?.closed.length) hooks.markClosed([...outcome.closed]);
  } catch {
    refreshFailed = true;
  }
  try {
    await hooks.refresh();
  } catch {
    refreshFailed = true;
  }
  const warnings = refreshFailed ? [t("js.rail.close.refresh")] : [];

  if (!outcome || outcome.stale) {
    hooks.toast([t(outcome ? "js.rail.close.stale" : "js.rail.close.unknown"), ...warnings], false);
  } else if (outcome.failed.length || outcome.unattempted.length || outcome.pre_cascade_failure) {
    const body = dialogBody(win.document, t, plan, outcome, error);
    for (const warning of warnings) body.appendChild(win.document.createElement("p")).textContent = warning;
    await win.wsConfirm(t("js.rail.close.result"), {
      body, opener, accept: null, cancel: t("js.alert.dismiss"),
    });
  } else {
    const target = label === id ? id : label + " (" + id + ")";
    hooks.toast([t("js.rail.close.success", target), ...warnings], warnings.length === 0);
  }
}

export function installRailClose(win: Window): void {
  if (win.WsRailClose) return;
  let active = false;
  win.WsRailClose = {
    async request(id, opener, hooks) {
      if (active || !validID(id) || hooks.guard(id) !== true) return;
      active = true;
      const { t } = hooks;
      try {
        const { data } = await post(win, id, "close-preview");
        if (!isClosePreview(data, id) || typeof win.wsConfirm !== "function") {
          hooks.toast([t("js.rail.close.unavailable")], false);
          return;
        }
        const accepted = await win.wsConfirm(t("js.rail.close.title"), {
          body: dialogBody(win.document, t, data), opener,
          accept: t("js.rail.close.accept"), cancel: t("js.confirm.cancel"),
        });
        if (accepted !== true || hooks.guard(id) !== true) return;
        await submit(win, data, opener, hooks);
      } finally {
        active = false;
        // wsConfirm restores a connected opener. Refocus by key if it vanished
        // during a swap, without stealing focus from another active control.
        if (win.document.activeElement === win.document.body) {
          if (opener?.isConnected) opener.focus({ preventScroll: true });
          if (win.document.activeElement === win.document.body) {
            hooks.refind(id)?.focus({ preventScroll: true });
          }
        }
      }
    },
  };
}
