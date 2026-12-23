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

type ActiveTone = "running" | "permission" | "compacting" | "holding";
type InactiveState = "idle" | "parked" | "archived" | "handed_off" | "closed";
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

const INACTIVE_ORDER: readonly InactiveState[] = ["idle", "parked", "archived", "handed_off", "closed"];
const INACTIVE_STATES: ReadonlySet<string> = new Set(INACTIVE_ORDER);
const ACTIVE_TONES: ReadonlySet<string> = new Set<ActiveTone>(["running", "permission", "compacting", "holding"]);

const inactiveCountKeys: Readonly<Record<InactiveState, string>> = {
  idle: "js.rail.close.count.idle",
  parked: "js.rail.close.count.parked",
  archived: "js.rail.close.count.archived",
  handed_off: "js.rail.close.count.handed_off",
  closed: "js.rail.close.count.closed",
};

const groupKeys: Readonly<Record<Group, string>> = {
  target: "js.rail.close.target",
  affected: "js.rail.close.affected",
  excluded: "js.rail.close.excluded",
  failed: "js.rail.close.failed",
  unattempted: "js.rail.close.unattempted",
  closed: "js.rail.close.closed",
};

// Own-property lookup keeps prototype names out of known-state lookups.
function stateKey(state: string): string | undefined {
  return Object.hasOwn(stateKeys, state) ? stateKeys[state as CloseState] : undefined;
}

function isInactiveState(state: string): state is InactiveState {
  return INACTIVE_STATES.has(state);
}

function activeTone(state: string): ActiveTone | undefined {
  return ACTIVE_TONES.has(state) ? (state as ActiveTone) : undefined;
}

function stateLabel(t: RailCloseHooks["t"], state: string): string {
  const key = stateKey(state);
  return key ? t(key) : state;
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
        typeof node.state !== "string") return false;
    const trimmedState = node.state.trim();
    if (!trimmedState || (!excluded && (trimmedState === "closed" || trimmedState === "handed_off"))) return false;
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

function inactiveCountsText(t: RailCloseHooks["t"], nodes: CloseNode[]): string {
  const counts: Partial<Record<InactiveState, number>> = {};
  for (const node of nodes) {
    if (isInactiveState(node.state)) {
      counts[node.state] = (counts[node.state] ?? 0) + 1;
    }
  }
  const parts: string[] = [];
  for (const state of INACTIVE_ORDER) {
    const count = counts[state];
    if (count) parts.push(t(inactiveCountKeys[state], count));
  }
  return parts.join(" · ");
}

function dialogBody(
  doc: Document, t: RailCloseHooks["t"], plan: ClosePreview,
  outcome?: CloseOutcome, error?: string,
): HTMLElement {
  const body = doc.createElement("div");
  body.className = "rail-close";
  body.setAttribute("data-mode", outcome ? "outcome" : "preview");
  body.tabIndex = 0;
  body.setAttribute("role", "region");
  body.setAttribute("aria-labelledby", "ws-confirm-message");

  function note(text: string): void {
    const p = body.appendChild(doc.createElement("p"));
    p.className = "rdnote bad";
    p.textContent = text;
  }

  function previewRow(node: CloseNode, showID: boolean): HTMLElement {
    const inactive = isInactiveState(node.state);
    const item = doc.createElement("li");
    item.className = inactive ? "rail-close-row is-quiet" : "rail-close-row";
    item.setAttribute("data-rid", node.id);
    item.setAttribute("title", node.id);

    const who = item.appendChild(doc.createElement("span"));
    who.className = "rail-close-who";
    who.appendChild(doc.createElement("bdi")).textContent = node.label;
    if (showID) {
      const rid = who.appendChild(doc.createElement("code"));
      rid.className = "rail-close-rid";
      rid.textContent = node.id;
    }

    const chip = item.appendChild(doc.createElement("span"));
    const tone = activeTone(node.state);
    chip.className = tone
      ? "rail-close-chip is-" + tone
      : inactive
        ? "rail-close-chip is-quiet"
        : "rail-close-chip";
    chip.textContent = stateLabel(t, node.state);
    return item;
  }

  function outcomeGroup(key: "failed" | "unattempted" | "closed", nodes: CloseNode[]): void {
    if (!nodes.length) return;
    const section = body.appendChild(doc.createElement("section"));
    section.setAttribute("data-group", key);
    section.appendChild(doc.createElement("h3")).textContent = t(groupKeys[key]);
    const list = section.appendChild(doc.createElement("ul"));
    for (const node of nodes) {
      const item = list.appendChild(doc.createElement("li"));
      item.setAttribute("data-rid", node.id);
      item.appendChild(doc.createElement("bdi")).textContent = node.label;
      item.appendChild(doc.createElement("code")).textContent = node.id;
    }
  }

  if (!outcome) {
    const notice = body.appendChild(doc.createElement("p"));
    notice.className = "rail-close-notice";
    notice.textContent = t("js.rail.close.effects");

    const targetSection = body.appendChild(doc.createElement("section"));
    targetSection.setAttribute("data-group", "target");
    targetSection.appendChild(doc.createElement("h3")).textContent = t(groupKeys.target);
    const targetList = targetSection.appendChild(doc.createElement("ul"));
    targetList.className = "rail-close-list";
    targetList.appendChild(previewRow(plan.target, false));

    if (plan.affected.length) {
      const active: CloseNode[] = [];
      const inactive: CloseNode[] = [];
      for (const node of plan.affected) {
        if (isInactiveState(node.state)) inactive.push(node);
        else active.push(node);
      }

      const section = body.appendChild(doc.createElement("section"));
      section.setAttribute("data-group", "affected");
      if (active.length) {
        section.appendChild(doc.createElement("h3")).textContent = t(groupKeys.affected);
      }
      const list = section.appendChild(doc.createElement("ol"));
      list.className = "rail-close-list";

      if (!inactive.length) {
        for (const node of active) list.appendChild(previewRow(node, false));
      } else {
        if (!active.length) list.setAttribute("aria-label", t(groupKeys.affected));
        const summaryKey = active.length
          ? (inactive.length === 1 ? "js.rail.close.inactive_summary.one" : "js.rail.close.inactive_summary.other")
          : (inactive.length === 1 ? "js.rail.close.affected_summary.one" : "js.rail.close.affected_summary.other");

        const button = section.appendChild(doc.createElement("button"));
        button.type = "button";
        button.className = "rail-close-disc";
        const txt = button.appendChild(doc.createElement("span"));
        txt.className = "rail-close-disc-txt";
        txt.textContent = t(summaryKey, inactive.length, inactiveCountsText(t, inactive));
        const act = button.appendChild(doc.createElement("span"));
        act.className = "rail-close-disc-act";

        let open = false;
        const renderAffected = () => {
          list.textContent = "";
          list.className = open ? "rail-close-list is-expanded" : "rail-close-list";
          // Expansion replaces active-only with the full backend deepest-first order.
          const visible = open ? plan.affected : active;
          for (const node of visible) list.appendChild(previewRow(node, open));
          list.hidden = visible.length === 0;
          button.setAttribute("aria-expanded", String(open));
          act.textContent = t(open ? "js.rail.close.collapse" : "js.rail.close.expand");
        };
        renderAffected();
        button.addEventListener("click", () => {
          open = !open;
          renderAffected();
          if (!open) body.scrollTop = 0;
        });
      }
    }

    if (plan.excluded.length) {
      const section = body.appendChild(doc.createElement("section"));
      section.setAttribute("data-group", "excluded");
      const list = section.appendChild(doc.createElement("ul"));
      list.className = "rail-close-list";
      list.setAttribute("aria-label", t(groupKeys.excluded));

      const button = section.appendChild(doc.createElement("button"));
      button.type = "button";
      button.className = "rail-close-disc";
      const txt = button.appendChild(doc.createElement("span"));
      txt.className = "rail-close-disc-txt";
      txt.textContent = t(
        plan.excluded.length === 1 ? "js.rail.close.excluded_summary.one" : "js.rail.close.excluded_summary.other",
        plan.excluded.length,
      );
      const act = button.appendChild(doc.createElement("span"));
      act.className = "rail-close-disc-act";

      let open = false;
      const renderExcluded = () => {
        list.textContent = "";
        list.className = open ? "rail-close-list is-expanded" : "rail-close-list";
        if (open) {
          for (const node of plan.excluded) list.appendChild(previewRow(node, true));
        }
        list.hidden = !open;
        button.setAttribute("aria-expanded", String(open));
        act.textContent = t(open ? "js.rail.close.collapse" : "js.rail.close.expand");
      };
      renderExcluded();
      button.addEventListener("click", () => {
        open = !open;
        renderExcluded();
      });
    }
  } else {
    if (outcome.pre_cascade_failure) note(t("js.rail.close.pre_cascade"));
    if (error) note(error);
    const nodes = new Map(plan.affected.map(node => [node.id, node]));
    nodes.set(plan.target.id, plan.target);
    for (const key of ["failed", "unattempted", "closed"] as const) {
      outcomeGroup(key, outcome[key].map(id => nodes.get(id)!));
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
