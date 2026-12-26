import { COMPACTION_HOLD_MS, holdConfirm, type HoldController } from "./hold-confirm.ts";
import type { ControlKey, ControlPlugin, ControlsPanel, CurlSlot, PanelOptions, PanelState, RestartKey, Selections, WorkflowMode } from "./session-controls.ts";

const visiblePermissionKeys = ["dashboardControl", "convHistory", "extChat", "computerUse", "curlAccess"] as const;
const livePermissionKeys = [...visiblePermissionKeys, "hiring"] as const;

export function permissionCount(s: Selections, includeHiring = true): number {
  const keys = includeHiring ? livePermissionKeys : visiblePermissionKeys;
  return keys.reduce((count, key) => count + Number(key === "extChat" ? s.extChat.length > 0 : s[key]), 0);
}

function add<K extends keyof HTMLElementTagNameMap>(parent: HTMLElement, tag: K, cls: string, text?: string) {
  const el = parent.ownerDocument.createElement(tag);
  el.className = "d-sc-" + cls;
  if (text) el.textContent = text;
  return parent.appendChild(el);
}

function button(parent: HTMLElement, cls: string, text?: string) {
  const el = add(parent, "button", cls, text);
  el.type = "button";
  return el;
}

// The curl footer's "Manage store" link opens Settings → HTTP Auth Store.
// Inside the dashboard shell wsOpenSettings shows Settings over the page, so a
// composer or new-session draft survives; elsewhere a new tab keeps it.
export const CURL_STORE_HREF = "/settings?section=http_auth";
function openCurlStore(win: (Window & { wsOpenSettings?: (href: string) => unknown }) | null) {
  if (!win) return;
  if (typeof win.wsOpenSettings === "function") win.wsOpenSettings(CURL_STORE_HREF);
  else win.open(CURL_STORE_HREF, "_blank", "noopener");
}

function attr(el: HTMLElement, name: string, value: string) {
  if (el.getAttribute(name) !== value) el.setAttribute(name, value);
}

function row(parent: HTMLElement, label: string, key?: ControlKey) {
  const el = button(parent, "row");
  if (key) el.dataset.control = key;
  if (key !== "extChat") el.setAttribute("role", "switch");
  el.setAttribute("aria-label", label);
  const meta = add(el, "span", "meta");
  const name = add(meta, "span", "name", label);
  const hint = add(meta, "span", "hint");
  const indicator = add(el, "span", key === "extChat" ? "disclosure" : "switch");
  indicator.setAttribute("aria-hidden", "true");
  return { el, name, hint, indicator };
}

type Row = ReturnType<typeof row>;

function column(parent: HTMLElement, label: string, note: string, count?: number) {
  const col = add(parent, "section", "column");
  col.setAttribute("aria-label", label);
  const head = add(col, "div", "heading");
  const name = add(head, "span", "title", label);
  if (count) add(name, "span", "total", String(count));
  return { col, note: add(head, "span", "note", note) };
}

function selection(ids: readonly string[]) {
  return new Set(ids.map(id => id.trim()).filter(Boolean));
}

interface CurlTarget { origin: string; host: string; path: string }

function curlTarget(slot: CurlSlot): CurlTarget {
  try {
    const url = new URL(slot.target_url);
    const path = url.pathname || "/";
    return { origin: url.protocol + "//" + url.host, host: url.host, path: path.endsWith("/") ? path : path + "/" };
  } catch {
    return { origin: slot.target_url, host: slot.target_url, path: "/" };
  }
}

const curlMethods: Record<string, string> = {
  bearer: "js.controls.curl_method.bearer", header: "js.controls.curl_method.header",
  basic: "js.controls.curl_method.basic", query: "js.controls.curl_method.query",
  oauth2_client_credentials: "js.controls.curl_method.oauth2_client_credentials",
  oauth2_device: "js.controls.curl_method.oauth2_device", oauth2_pkce: "js.controls.curl_method.oauth2_pkce",
};

// Slots several of which can match one request: ws/curl refuses an
// unqualified call to them (fail-closed) until the caller names a slot.
export function curlCollisions(slots: readonly CurlSlot[]): CurlSlot[][] {
  const groups: CurlSlot[][] = [];
  const seen = new Set<CurlSlot>();
  const targets = new Map(slots.map(s => [s, curlTarget(s)]));
  for (const a of slots) {
    if (seen.has(a)) continue;
    const ta = targets.get(a)!;
    const group = [a];
    for (const b of slots) {
      if (b === a || seen.has(b)) continue;
      const tb = targets.get(b)!;
      if (ta.origin === tb.origin && (ta.path.startsWith(tb.path) || tb.path.startsWith(ta.path))) group.push(b);
    }
    if (group.length < 2) continue;
    for (const s of group) seen.add(s);
    groups.push(group);
  }
  return groups;
}

// Keep only display metadata: the slot view never carries secret material,
// and nothing else of the answer is retained.
export function curlSlotsFrom(data: unknown): CurlSlot[] | undefined {
  const list = (data as { slots?: unknown } | null)?.slots;
  if (!Array.isArray(list)) return undefined;
  const out: CurlSlot[] = [];
  for (const x of list as Record<string, unknown>[]) {
    if (!x || typeof x.id !== "string" || !x.id || typeof x.slot !== "string" || typeof x.target_url !== "string") continue;
    const text = (v: unknown) => typeof v === "string" && v ? v : undefined;
    out.push({
      id: x.id, slot: x.slot, target_url: x.target_url,
      visibility: text(x.visibility) ?? "", auth_method: text(x.auth_method) ?? "",
      alias: text(x.alias), git_host: text(x.git_host), provider_ref: text(x.provider_ref),
      allow_http_plaintext: x.allow_http_plaintext === true,
    });
  }
  return out;
}

// Slot grants are additive only for listed explicit-grant slots; a revoke of
// any held ID (including a deleted slot) is always allowed.
export function curlGrantAllowed(s: Pick<PanelState, "curlSlots" | "curlSlotGrants">, next: readonly string[]) {
  const held = new Set(s.curlSlotGrants ?? []);
  const explicit = new Set((s.curlSlots ?? []).filter(x => x.visibility === "explicit-grant").map(x => x.id));
  return next.every(id => held.has(id) || explicit.has(id));
}

export function mount(host: HTMLElement, options: PanelOptions): ControlsPanel {
  const { tr, surface } = options;
  const draft = surface === "new";
  const holds = draft ? undefined : holdConfirm(window);
  const listeners = new AbortController();
  const { signal } = listeners;
  let state: PanelState | undefined;
  let revision: number | undefined;
  let expanded = false;
  let resized = false;
  let preRouterChip: HTMLElement | undefined;
  const compacting = new Map<HTMLButtonElement, HoldController>();

  const root = host.ownerDocument.createElement("div");
  root.className = "d-session-controls";
  root.dataset.surface = surface;
  root.setAttribute("role", surface === "composer" ? "dialog" : "group");
  root.setAttribute("aria-label", tr("js.controls.title"));
  root.hidden = true;
  const header = add(root, "div", "header");
  const title = add(header, "div", "caption");
  add(title, "span", "eyebrow", tr(draft ? "js.lead.title" : "js.controls.live"));
  add(title, "strong", "heading-text", tr("js.controls.title"));
  const close = button(header, "close", "×");
  close.setAttribute("aria-label", tr("js.lead.ns.close"));
  close.addEventListener("click", () => options.close(), { signal });
  root.addEventListener("keydown", e => {
    if (e.key !== "Escape" || e.defaultPrevented) return;
    e.preventDefault();
    e.stopPropagation();
    options.close();
  }, { signal });

  const summary = add(root, "div", "summary");
  const chips = add(summary, "div", "chips");
  const none = add(chips, "span", "empty", tr("js.controls.none"));
  const boardChip = add(chips, "span", "chip", tr("js.controls.whiteboard"));
  const sidecarChip = add(chips, "span", "chip", tr("js.router.sidecar"));
  const permissions = tr("js.controls.permissions");
  const counter = add(summary, "div", "counter");
  add(counter, "span", "counter-label", permissions);
  const count = add(counter, "b", "count");
  const meter = add(counter, "span", "meter");
  meter.setAttribute("aria-hidden", "true");
  const permissionKeys = draft ? visiblePermissionKeys : livePermissionKeys;
  const segments = Array.from({ length: permissionKeys.length }, () => add(meter, "i", "segment"));

  const columns = add(root, "div", "columns");
  const { col: modes, note: remember } = column(columns, tr("js.controls.modes"), tr("js.controls.remember"));
  const unsupported = tr("js.controls.unsupported");
  const unavailable = add(modes, "div", "unavailable", unsupported);
  const board = row(modes, tr("js.controls.whiteboard"), "whiteboardOnly");
  const sub = add(modes, "div", "sub");
  const sidecar = row(sub, tr("js.router.board"), "whiteboardSidecar");
  const workflow = draft ? undefined : add(modes, "div", "workflow");
  const preRouter = row(modes, tr("js.controls.pre_router"), "userMessagePreRouter");
  preRouter.el.classList.add("d-sc-pre-router");

  const { col: rights } = column(columns, permissions, tr("js.controls.reset"), permissionKeys.length);
  const dashboard = row(rights, tr("js.dc.short"), "dashboardControl");
  const history = row(rights, tr("js.controls.history"), "convHistory");
  const chat = row(rights, tr("js.lead.ext_chat"), "extChat");
  const list = add(rights, "div", "sub");
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", tr("js.lead.ext_chat"));
  const plugins = new Map<string, Row>();
  const computer = row(rights, tr("js.computer_use.title"), "computerUse");
  const curl = row(rights, tr("js.controls.curl"), "curlAccess");
  // Grant surfaces stay outside agent DOM snapshots and synthetic clicks.
  curl.el.dataset.wsDomExclude = "1";
  const curlSub = add(rights, "div", "sub");
  curlSub.classList.add("d-sc-curl");
  curlSub.dataset.wsDomExclude = "1";
  curlSub.setAttribute("role", "group");
  curlSub.setAttribute("aria-label", tr("js.controls.curl_slots"));
  curlSub.hidden = true;
  const curlKeys = new Map<string, Row>();
  let curlDrawn = "";
  const hiring = draft ? undefined : row(rights, tr("js.hire.root.title"), "hiring");

  const notice = add(root, "div", "notice");
  notice.setAttribute("role", "status");
  notice.setAttribute("aria-live", "polite");
  const footer = add(root, "div", "footer");
  const footerModes = add(footer, "span", "reminder", tr("js.controls.footer_modes"));
  add(footer, "span", "reminder", tr("js.controls.footer_permissions"));

  function toggle(target: Row, key: Exclude<ControlKey, "extChat">) {
    if (state && !target.el.disabled) options.change(key, !state[key]);
  }

  const boardHold = holds?.attach(board.el, {
    duration: () => state?.whiteboardOnly ? 1500 : 500,
    rejectText: () => state?.whiteboardOnly ? "" : tr("js.wbonly.on.reject"),
    onConfirm: (_, held) => { if (held) toggle(board, "whiteboardOnly"); },
  });
  function bind(target: Row, key: Exclude<ControlKey, "extChat">) {
    target.el.addEventListener("click", () => toggle(target, key), { signal });
  }
  // A live change compacts the session, so it needs a hold. A draft has
  // nothing to compact and keeps the plain click.
  function bindCompacting(el: HTMLButtonElement, confirm: () => void) {
    if (draft) return el.addEventListener("click", confirm, { signal });
    const controller = holds?.attach(el, {
      duration: COMPACTION_HOLD_MS,
      rejectText: tr("js.hold.hint"),
      onConfirm: (_, held) => { if (held) confirm(); },
    });
    if (controller) compacting.set(el, controller);
  }
  if (draft) bind(board, "whiteboardOnly");
  bindCompacting(sidecar.el, () => toggle(sidecar, "whiteboardSidecar"));
  bind(preRouter, "userMessagePreRouter");
  bind(dashboard, "dashboardControl");
  bind(history, "convHistory");
  bind(computer, "computerUse");
  curl.el.addEventListener("click", event => { if (event.isTrusted === true) toggle(curl, "curlAccess"); }, { signal });
  if (hiring) bind(hiring, "hiring");

  curlSub.addEventListener("click", event => {
    if (event.isTrusted !== true || !state || curlSub.hidden) return;
    const el = event.target instanceof Element ? event.target.closest<HTMLButtonElement>("[data-curl-slot]") : null;
    const id = el?.dataset.curlSlot;
    if (!el || el.disabled || !id || curlKeys.get(id)?.el !== el) return;
    const next = selection(state.curlSlotGrants ?? []);
    if (!next.delete(id)) next.add(id);
    const ids = [...next].sort();
    if (curlGrantAllowed(state, ids)) options.change("curlSlotGrants", ids);
  }, { signal });
  curlSub.addEventListener("click", event => {
    if (event.isTrusted !== true || curlSub.hidden) return;
    const el = event.target instanceof Element ? event.target.closest("[data-curl-store]") : null;
    if (!el) return;
    if (options.openStore) options.openStore();
    else openCurlStore(curlSub.ownerDocument.defaultView);
  }, { signal });

  chat.el.addEventListener("click", () => {
    if (!state || chat.el.disabled) return;
    expanded = !expanded;
    update(state);
  }, { signal });
  list.addEventListener("click", event => {
    const el = event.target instanceof Element ? event.target.closest<HTMLButtonElement>("[data-plugin-id]") : null;
    const id = el?.dataset.pluginId;
    if (!state || !el || el.disabled || !id || !expanded || plugins.get(id)?.el !== el) return;
    const next = selection(state.extChat);
    if (!next.delete(id)) next.add(id);
    options.change("extChat", [...next].sort());
  }, { signal });

  function show(el: HTMLElement, visible: boolean) {
    if (el.hidden === !visible) return;
    el.hidden = !visible;
    resized = true;
  }

  function text(el: HTMLElement, value: string) {
    if (el.textContent === value) return;
    el.textContent = value;
    resized = true;
  }

  function draw(target: Row, checked: boolean, disabled: boolean, hint: string, description = hint) {
    const { el } = target;
    if (disabled || el.getAttribute("aria-checked") !== String(checked)) compacting.get(el)?.cancel();
    if (el.disabled !== disabled) el.disabled = disabled;
    if (target !== chat) attr(el, "aria-checked", String(checked));
    text(target.hint, hint);
    attr(el, "title", description);
    attr(el, "aria-description", description);
  }

  function modeTitle(mode: WorkflowMode) {
    return tr(mode === "wsflow" ? "js.workflow.mode.wsflow.title" : "js.workflow.mode.vanilla.title");
  }

  function workflowGroup(parent: HTMLElement, key: "mode" | "posture", label: string) {
    const group = add(parent, "div", "workflow-" + key);
    group.setAttribute("role", "group");
    group.setAttribute("aria-label", label);
    return group;
  }

  function resetButton(parent: HTMLElement, key: "mode" | "posture") {
    const reset = button(parent, "workflow-reset");
    reset.dataset.workflowReset = key;
    return reset;
  }

  function mountMode(parent: HTMLElement) {
    const label = tr("js.lead.workflow_mode.label");
    const group = workflowGroup(parent, "mode", label);
    group.dataset.control = "workflowMode";
    const head = add(group, "div", "workflow-heading");
    add(head, "span", "name", label);
    const badge = add(head, "span", "workflow-override", tr("js.controls.workflow_override"));
    const bar = add(group, "div", "workflow-options");
    function bindMode(el: HTMLButtonElement, mode: WorkflowMode | "") {
      bindCompacting(el, () => {
        if (state && !el.disabled) options.workflow?.({ workflow_mode: mode });
      });
      return el;
    }
    const choices = (["wsflow", "vanilla"] as const).map(mode => {
      const el = bindMode(button(bar, "workflow-option", modeTitle(mode)), mode);
      el.dataset.workflowMode = mode;
      return { el, mode };
    });
    const hint = add(group, "span", "hint");
    const reset = bindMode(resetButton(group, "mode"), "");
    const chip = add(chips, "span", "chip");
    let active: WorkflowMode | undefined;
    let target: WorkflowMode | undefined;
    return (s: PanelState, visible: boolean) => {
      const changed = active !== s.workflowModeEffective || target !== s.workflowModeWorkspace;
      active = s.workflowModeEffective;
      target = s.workflowModeWorkspace;
      show(group, visible);
      show(chip, visible);
      show(badge, visible && active !== target);
      if (active) text(chip, modeTitle(active));
      if (target) text(reset, tr("js.lead.workflow_mode.default", modeTitle(target)));
      const warning = tr("js.controls.workflow_mode_hint");
      const plain = tr("js.lead.workflow_mode.plain_hint");
      text(hint, s.workflowModePlainFolder ? plain : warning);
      function action(el: HTMLButtonElement, blocked: boolean, description: string) {
        const disabled = !visible || s.busy || blocked || !options.workflow || !compacting.has(el);
        if (disabled || changed) compacting.get(el)?.cancel();
        if (el.disabled !== disabled) el.disabled = disabled;
        const title = disabled ? description : description + " · " + tr("js.hold.hint");
        attr(el, "title", title);
        attr(el, "aria-description", title);
      }
      for (const { el, mode } of choices) {
        const unavailable = mode === "wsflow" && !!s.workflowModePlainFolder;
        attr(el, "aria-pressed", String(mode === active));
        const summary = tr(mode === "wsflow" ? "js.workflow.mode.wsflow.summary" : "js.workflow.mode.vanilla.summary");
        action(el, unavailable || mode === active, unavailable ? plain : summary + " · " + warning);
      }
      action(reset, !s.workflowModeSessionOverride, warning);
    };
  }

  function mountPosture(parent: HTMLElement) {
    const label = tr("js.lead.workflow_prefer_subagent.label");
    const group = workflowGroup(parent, "posture", label);
    const toggle = row(group, label);
    toggle.el.dataset.control = "workflowPreferSubagent";
    const badge = add(toggle.name, "span", "workflow-override", tr("js.controls.workflow_override"));
    const reset = resetButton(group, "posture");
    const description = tr("js.lead.workflow_prefer_subagent.description");
    toggle.el.addEventListener("click", () => {
      if (state && !toggle.el.disabled) {
        options.workflow?.({ workflow_prefer_subagent: state.workflowPreferSubagent === "on" ? "off" : "on" });
      }
    }, { signal });
    reset.addEventListener("click", () => {
      if (!reset.disabled) options.workflow?.({ workflow_prefer_subagent: "" });
    }, { signal });
    return (s: PanelState, visible: boolean) => {
      const disabled = !visible || s.busy || !options.workflow;
      show(group, visible);
      show(badge, visible && s.workflowPreferSubagent !== s.workflowPreferSubagentWorkspace);
      draw(toggle, s.workflowPreferSubagent === "on", disabled, description);
      const value = tr(s.workflowPreferSubagentWorkspace === "on" ? "js.settings.on" : "js.settings.off");
      const title = tr("js.lead.workflow_mode.default", value);
      text(reset, title);
      attr(reset, "title", title);
      const resetDisabled = disabled || !s.workflowPreferSubagentSessionOverride;
      if (reset.disabled !== resetDisabled) reset.disabled = resetDisabled;
    };
  }

  let drawMode: ReturnType<typeof mountMode> | undefined;
  let drawPosture: ReturnType<typeof mountPosture> | undefined;

  function drawWorkflow(s: PanelState) {
    if (!workflow) return false;
    const mode = s.capable && !!s.workflowModeSupported && !!s.workflowModeEffective && !!s.workflowModeWorkspace;
    const posture = s.capable && !!s.workflowPreferSubagentSupported
      && !!s.workflowPreferSubagent && !!s.workflowPreferSubagentWorkspace;
    show(workflow, mode || posture);
    show(remember, !mode && !posture);
    show(footerModes, !mode && !posture);
    if (mode) drawMode ??= mountMode(workflow);
    if (posture) drawPosture ??= mountPosture(workflow);
    drawMode?.(s, mode);
    drawPosture?.(s, posture);
    return mode;
  }

  function drawPlugins(s: PanelState) {
    const selected = selection(s.extChat);
    const empty = !selected.size && !s.plugins.length;
    if (empty) expanded = false;
    draw(chat, false, empty, tr(empty ? "js.lead.ext_chat.empty" : "js.controls.chat_hint"),
      tr(empty ? "js.lead.ext_chat.empty" : "js.lead.ext_chat.hint"));
    text(chat.indicator, selected.size ? String(selected.size) : tr("js.dc.off"));
    attr(chat.el, "aria-expanded", String(expanded));
    show(list, expanded);
    if (!expanded) {
      if (plugins.size) {
        list.replaceChildren();
        plugins.clear();
      }
      return;
    }

    // Preserve grants for disappeared plugins until the user revokes them.
    const items = new Map<string, ControlPlugin>();
    for (const plugin of s.plugins) {
      const id = plugin.plugin_id.trim();
      if (id) items.set(id, plugin);
    }
    const ids = new Set([...items.keys(), ...selected]);
    for (const [id, target] of plugins) {
      if (ids.has(id)) continue;
      target.el.remove();
      plugins.delete(id);
      resized = true;
    }
    let cursor = list.firstElementChild;
    for (const id of ids) {
      const plugin = items.get(id);
      const name = plugin?.display_name || id;
      let target = plugins.get(id);
      if (!target) {
        target = row(list, name);
        target.el.dataset.pluginId = id;
        plugins.set(id, target);
        resized = true;
      }
      if (cursor !== target.el) list.insertBefore(target.el, cursor);
      cursor = target.el.nextElementSibling;
      text(target.name, name);
      attr(target.el, "aria-label", name);
      const status = plugin?.status;
      const hint = !plugin ? tr("js.lead.ext_chat.status.unavailable")
        : status === "stopped" ? tr("js.lead.ext_chat.status.stopped")
        : status && status !== "ready" ? status : "";
      draw(target, selected.has(id), s.busy, hint, [id, hint].filter(Boolean).join(" · "));
    }
  }

  function curlSummary(s: PanelState) {
    if (!s.curlSupported || !s.curlAccess || s.curlSlotsStatus !== "ready") return "";
    const slots = s.curlSlots ?? [];
    const held = selection(s.curlSlotGrants ?? []);
    const shared = slots.filter(x => x.visibility === "default-shared").length;
    const granted = slots.filter(x => x.visibility === "explicit-grant" && held.has(x.id)).length;
    return tr("js.controls.curl_summary", shared, granted);
  }

  function heading(parent: HTMLElement, label: string, code: string, n: string) {
    const el = add(parent, "div", "curl-label", label);
    add(el, "code", "curl-code", code);
    add(el, "span", "curl-n", n);
    return el;
  }

  function drawCurl(s: PanelState) {
    const visible = s.curlSupported && s.curlAccess;
    show(curlSub, visible);
    if (!visible) {
      if (curlDrawn) {
        curlSub.replaceChildren();
        curlKeys.clear();
        curlDrawn = "";
      }
      return;
    }
    const slots = s.curlSlots ?? [];
    const held = selection(s.curlSlotGrants ?? []);
    const status = s.curlSlotsStatus ?? "idle";
    const disabled = s.busy;
    // Rebuild only when the inputs change so focus survives polling redraws.
    const key = JSON.stringify([status, slots, [...held], disabled]);
    if (key === curlDrawn) return;
    const focused = (curlSub.ownerDocument.activeElement as HTMLElement | null)?.dataset?.curlSlot;
    curlDrawn = key;
    curlKeys.clear();
    curlSub.replaceChildren();
    resized = true;
    const shared = slots.filter(x => x.visibility === "default-shared");
    const explicit = slots.filter(x => x.visibility === "explicit-grant");
    const known = new Set(slots.map(x => x.id));

    heading(curlSub, tr("js.controls.curl_shared"), "default-shared", String(shared.length));
    const chips = add(curlSub, "div", "curl-shared");
    if (shared.length) {
      for (const x of shared) {
        const t = curlTarget(x);
        const chip = add(chips, "span", "curl-chip",
          t.host + " · " + (x.provider_ref ? tr("js.controls.curl_linked") : x.slot));
        chip.title = tr("js.controls.curl_shared_title");
      }
    } else if (status === "ready") add(chips, "span", "curl-empty", tr("js.controls.curl_shared_none"));

    const granted = explicit.filter(x => held.has(x.id));
    heading(curlSub, tr("js.controls.curl_explicit"), "explicit-grant", granted.length + " / " + explicit.length);
    const rows: [string, CurlSlot | undefined][] = [
      ...explicit.map(x => [x.id, x] as [string, CurlSlot]),
      // A held grant the list no longer offers stays visible so it can be revoked.
      ...(status === "ready" ? [...held].filter(id => !known.has(id)).map(id => [id, undefined] as [string, undefined]) : []),
    ];
    for (const [id, x] of rows) {
      const t = x ? curlTarget(x) : undefined;
      const label = t ? t.host + (t.path !== "/" ? t.path.replace(/\/$/, "") : "") : id;
      const target = row(curlSub, label);
      target.el.setAttribute("role", "checkbox");
      target.el.dataset.curlSlot = id;
      target.indicator.className = "d-sc-check";
      target.name.replaceChildren();
      add(target.name, "code", "curl-target", label);
      add(target.name, "span", "curl-sep", " · ");
      add(target.name, "span", "curl-slot", x?.slot ?? id);
      const method = x ? curlMethods[x.auth_method] : undefined;
      const hints = x ? [
        method ? tr(method) : x.auth_method,
        x.git_host ? tr("js.controls.curl_git_host", x.git_host) : "",
        x.alias ? tr("js.controls.curl_alias", x.alias) : "",
        x.allow_http_plaintext ? tr("js.controls.curl_http") : "",
      ].filter(Boolean).join(" · ") : tr("js.controls.curl_slot_missing");
      const on = held.has(id);
      // A missing slot can only be revoked; it is never re-granted here.
      draw(target, on, disabled || (!x && !on), hints, [id, hints].join(" · "));
      target.el.setAttribute("aria-label", label + " · " + (x?.slot ?? id));
      curlKeys.set(id, target);
      if (focused === id && !target.el.disabled) target.el.focus({ preventScroll: true });
    }
    // An unread list (no permission yet) offers nothing, like a failed read.
    const empty = status === "loading" ? "js.controls.curl_loading"
      : status !== "ready" ? "js.controls.curl_unavailable"
      : !rows.length ? "js.controls.curl_explicit_none" : "";
    if (empty) {
      const hint = add(curlSub, "div", "curl-empty", tr(empty));
      if (status === "error") hint.setAttribute("role", "status");
    }

    for (const group of curlCollisions([...shared, ...granted])) {
      const [first] = group;
      const last = group.at(-1);
      if (!first || !last) continue;
      const box = add(curlSub, "div", "curl-collide");
      box.setAttribute("role", "status");
      add(box, "b", "curl-collide-title", tr("js.controls.curl_collision", curlTarget(first).host, group.length,
        group.map(x => x.slot).join(", ")));
      add(box, "span", "curl-collide-fix", tr("js.controls.curl_collision_fix", last.slot));
    }
    const foot = add(curlSub, "div", "curl-foot");
    add(foot, "span", "curl-foot-note", tr("js.controls.curl_new_slots"));
    const store = button(foot, "curl-store", tr("js.controls.curl_manage_store"));
    store.dataset.curlStore = "";
    store.setAttribute("data-ws-dom-exclude", "1");
  }

  function restart(key: RestartKey, target: Row) {
    const band = add(rights, "div", "restart");
    target.el.after(band);
    const badge = add(band, "span", "badge", tr("js.dc.pending.badge"));
    const label = tr("js.dc.stop_now");
    const stop = button(band, "stop", label);
    function confirm(held: boolean) {
      if (!stop.disabled && state?.pending?.includes(key) && (held || state.safeStop)) options.stop?.(key, held);
    }
    const controller = holds?.attach(stop, {
      shouldHold: () => !state?.safeStop,
      onConfirm: (_, held) => confirm(held),
    });
    if (!controller) stop.addEventListener("click", () => confirm(false), { signal });
    return {
      controller,
      update(s: PanelState, revised: boolean) {
        const pending = !!s.pending?.includes(key);
        const safe = !!s.safeStop;
        const disabled = !pending || !options.stop || s.busy || (!safe && !controller);
        const changed = stop.dataset.safe !== String(Number(safe)) || stop.disabled !== disabled;
        show(band, pending);
        if (pending) attr(badge, "data-restart", key);
        else if (badge.hasAttribute("data-restart")) badge.removeAttribute("data-restart");
        show(stop, !!options.stop);
        if (changed || revised) {
          stop.disabled = disabled;
          attr(stop, "data-stop", key);
          attr(stop, "data-safe", String(Number(safe)));
          const hint = safe ? label : label + " · " + tr("js.hold.hint");
          attr(stop, "title", hint);
          attr(stop, "aria-label", target.name.textContent + " · " + hint);
          controller?.sync();
        }
      },
    };
  }
  const restarts = draft ? [] : [
    restart("dashboardControl", dashboard), restart("convHistory", history),
    restart("extChat", chat), restart("computerUse", computer),
  ];
  host.appendChild(root);

  function update(s: PanelState) {
    if (signal.aborted) return;
    const revised = revision !== s.revision;
    revision = s.revision;
    state = s;
    const on = s.capable && s.whiteboardOnly;
    const preRouterOn = s.capable && s.preRouterSupported && s.userMessagePreRouter;
    const boardBusy = draft ? s.busy : (s.boardBusy ?? s.busy);
    const boardDisabled = boardBusy || !s.capable || (!draft && !boardHold);
    if (revised || boardDisabled || board.el.getAttribute("aria-checked") !== String(on)) boardHold?.cancel();
    if (revised) for (const hold of compacting.values()) hold.cancel();
    show(root, true);
    const workflowMode = drawWorkflow(s);
    show(none, !on && !preRouterOn && !workflowMode);
    show(boardChip, on);
    show(sidecarChip, on && s.whiteboardSidecar);
    if (preRouterOn && !preRouterChip) {
      preRouterChip = add(chips, "span", "chip", tr("js.controls.pre_router"));
      resized = true;
    }
    if (preRouterChip) show(preRouterChip, preRouterOn);
    const n = permissionCount(s, !draft);
    text(count, n + " / " + segments.length);
    segments.forEach((segment, i) => segment.classList.toggle("is-on", i < n));

    show(unavailable, !s.capable);
    show(board.el, s.capable);
    show(preRouter.el, s.capable && s.preRouterSupported);
    draw(preRouter, s.userMessagePreRouter, s.busy || !s.preRouterSupported,
      tr("js.controls.pre_router_hint"), tr("js.controls.pre_router_hint"));
    const holdHint = tr(on ? "js.wbonly.off.title" : "js.wbonly.on.title");
    draw(board, on, boardDisabled, draft ? tr("js.controls.whiteboard_hint") : holdHint,
      draft ? tr("js.lead.wb_only.hint") : holdHint);
    show(sub, on);
    const sidecarHint = !s.sidecarSupported ? unsupported
      : tr(s.sidecarBusy ? "js.controls.sidecar_busy" : "js.controls.sidecar_hint");
    // Hiding the parent only hides the row by inheritance, so disable it too.
    const sidecarDisabled = !on || s.busy || !s.sidecarSupported || s.sidecarBusy || (!draft && !compacting.has(sidecar.el));
    draw(sidecar, on && s.whiteboardSidecar, sidecarDisabled, sidecarHint,
      draft || sidecarDisabled ? sidecarHint : sidecarHint + " · " + tr("js.hold.hint"));
    draw(dashboard, s.dashboardControl, s.busy || !s.dashboardSupported,
      s.dashboardSupported ? tr("js.controls.dashboard_hint") : unsupported,
      s.dashboardSupported ? tr("js.dc.desc") : unsupported);
    draw(history, s.convHistory, s.busy, tr("js.controls.history_hint"), tr("js.lead.conv_history.hint"));
    drawPlugins(s);
    const computerHint = !s.computerSupported ? unsupported : s.readOnly ? tr("js.computer_use.read_only") : "";
    draw(computer, s.computerUse, s.busy || !s.computerSupported,
      computerHint || tr("js.controls.computer_hint"), computerHint || tr("js.computer_use.hint"));
    const curlHint = !s.curlSupported ? unsupported : s.readOnly ? tr("js.controls.curl_read_only") : "";
    draw(curl, s.curlAccess, s.busy || !s.curlSupported,
      curlHint || curlSummary(s) || tr("js.controls.curl_hint"), curlHint || tr("js.controls.curl_desc"));
    drawCurl(s);
    if (hiring) {
      const hiringHint = s.hiringDisabled ? s.hiringReason || tr("js.hire.root.lock.unknown") : "";
      draw(hiring, s.hiring, s.busy || s.hiringDisabled,
        hiringHint || tr("js.controls.hiring_hint"), hiringHint || tr("js.hire.root.desc"));
    }
    for (const item of restarts) item.update(s, revised);
    text(notice, s.notice || "");
    if (resized) {
      resized = false;
      options.resize?.();
    }
  }

  return {
    update,
    focus() {
      if (!signal.aborted) (root.querySelector<HTMLButtonElement>("[data-control]:enabled") ?? close).focus();
    },
    destroy() {
      listeners.abort();
      boardHold?.destroy();
      for (const hold of compacting.values()) hold.destroy();
      compacting.clear();
      for (const item of restarts) item.controller?.destroy();
      plugins.clear();
      state = undefined;
      root.remove();
    },
  };
}
