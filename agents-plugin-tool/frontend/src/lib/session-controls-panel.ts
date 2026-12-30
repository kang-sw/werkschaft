import { COMPACTION_HOLD_MS, holdConfirm, type HoldController } from "./hold-confirm.ts";
import type { ControlKey, ControlPlugin, ControlsPanel, CurlSlot, PanelOptions, PanelState, PrepareMode, RemoteProfile, RestartKey, Selections, WorkflowMode } from "./session-controls.ts";

const permissionKeys = ["dashboardControl", "convHistory", "extChat", "computerUse", "computerUseRemote", "curlSlotGrants", "hiring"] as const;
type PermissionKey = typeof permissionKeys[number];

// Count each grant group once, regardless of the number of selected IDs.
function visiblePermissionKeys(s: PanelState, includeHiring = true): PermissionKey[] {
  return permissionKeys.filter(key => {
    if (key === "computerUseRemote") return remoteVisible(s);
    if (key === "curlSlotGrants") return s.curlSlotsSupported;
    return includeHiring || key !== "hiring";
  });
}

export function permissionCount(s: Selections & { curlSlotsSupported?: boolean }, includeHiring = true): number {
  return permissionKeys.filter(key => {
    if (key === "curlSlotGrants") return s.curlSlotsSupported !== false && !!s.curlSlotGrants?.length;
    if (key === "extChat") return s.extChat.length > 0;
    return (includeHiring || key !== "hiring") && s[key];
  }).length;
}

// The remote row shows for a supporting daemon, and for a stale grant so it
// can still be revoked. An old daemon never reports the field.
export function remoteVisible(s: PanelState): boolean {
  return s.computerRemoteSupported === true || !!s.computerUseRemote;
}

// The pending or bound profile only when it is currently offered.
export function remoteChoice(s: PanelState): RemoteProfile | undefined {
  const name = s.computerRemoteProfile || "";
  return name ? s.computerRemoteProfiles?.find(p => p.name === name) : undefined;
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

// The curl summary bar's "Manage store" link opens Settings → HTTP Auth Store.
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

let hintId = 0;

// Keys stay literal so key scans can find them.
const prepareStages: readonly { mode: PrepareMode; label: string; description: string }[] = [
  { mode: "off", label: "js.controls.prepare.off", description: "js.controls.prepare.off_description" },
  { mode: "shadow", label: "js.controls.prepare.shadow", description: "js.controls.prepare.shadow_description" },
  { mode: "warn", label: "js.controls.prepare.warn", description: "js.controls.prepare.warn_description" },
  { mode: "enforce", label: "js.controls.prepare.enforce", description: "js.controls.prepare.enforce_description" },
];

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
      alias: text(x.alias), git_host: text(x.git_host), linked_provider: text(x.linked_provider),
      allow_http_plaintext: x.allow_http_plaintext === true,
    });
  }
  return out;
}

// An incomplete entry cannot identify a configured credential. Treat any
// existing grant for it like a missing slot until the list is complete.
function explicitSlot(x: CurlSlot) {
  return x.visibility === "explicit-grant" && !!x.slot.trim()
    && !!x.target_url.trim() && !!x.auth_method.trim();
}

// Slot grants are additive only for listed explicit-grant slots; a revoke of
// any held ID (including a deleted slot) is always allowed.
export function curlGrantAllowed(s: Pick<PanelState, "curlSlots" | "curlSlotGrants">, next: readonly string[]) {
  const held = new Set(s.curlSlotGrants ?? []);
  const explicit = new Set((s.curlSlots ?? []).filter(explicitSlot).map(x => x.id));
  return next.every(id => held.has(id) || explicit.has(id));
}

export function mount(host: HTMLElement, options: PanelOptions): ControlsPanel {
  const { tr, surface } = options;
  const tips = window.WsInfoTip;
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
  // One segment per visible permission row; update() resizes it.
  const segments: HTMLElement[] = [];

  function help(parent: HTMLElement, label: string, text: string) {
    const tip = tips.create(parent.ownerDocument, text, label + " · " + tr("js.lmenu.help"));
    parent.appendChild(tip.el);
    return tip;
  }

  function row(parent: HTMLElement, label: string, key?: ControlKey, brief = "", kind = key === "extChat" ? "disclosure" : "switch") {
    const wrap = add(parent, "div", "row");
    const meta = add(wrap, "span", "meta");
    const name = add(meta, "span", "name", label);
    const hint = add(meta, "span", "hint");
    hint.id = "d-sc-hint-" + ++hintId;
    const tip = help(wrap, label, "");
    const el = button(wrap, "toggle");
    if (key) el.dataset.control = key;
    if (kind !== "disclosure") el.setAttribute("role", kind);
    el.setAttribute("aria-label", label);
    el.setAttribute("aria-describedby", hint.id);
    const indicator = add(el, "span", kind);
    indicator.setAttribute("aria-hidden", "true");
    return { wrap, meta, el, name, hint, brief, indicator, tip };
  }
  type Row = ReturnType<typeof row>;

  const columns = add(root, "div", "columns");
  function column(label: string, note: string) {
    const col = add(columns, "section", "column");
    col.setAttribute("aria-label", label);
    const head = add(col, "div", "heading");
    const name = add(head, "span", "title", label);
    return { col, name, note: help(head, label, note).el };
  }
  const { col: modes, note: remember } = column(tr("js.controls.modes"), tr("js.controls.footer_modes"));
  const unsupported = tr("js.controls.unsupported");
  const unavailable = add(modes, "div", "unavailable", unsupported);
  const board = row(modes, tr("js.controls.whiteboard"), "whiteboardOnly", tr("js.controls.whiteboard_hint"));
  const sub = add(modes, "div", "sub");
  const sidecar = row(sub, tr("js.router.board"), "whiteboardSidecar");
  const workflow = draft ? undefined : add(modes, "div", "workflow");
  const preRouter = row(modes, tr("js.controls.pre_router"), "userMessagePreRouter");
  preRouter.wrap.classList.add("d-sc-pre-router");

  const rightsColumn = column(permissions, tr("js.controls.footer_permissions"));
  const rights = rightsColumn.col;
  const total = add(rightsColumn.name, "span", "total");
  const dashboard = row(rights, tr("js.dc.short"), "dashboardControl", tr("js.controls.dashboard_hint"));
  const history = row(rights, tr("js.controls.history"), "convHistory", tr("js.controls.history_hint"));
  const chat = row(rights, tr("js.lead.ext_chat"), "extChat", tr("js.controls.chat_hint"));
  const list = add(rights, "div", "sub");
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", tr("js.lead.ext_chat"));
  const plugins = new Map<string, Row>();
  const computer = row(rights, tr("js.computer_use.title"), "computerUse", tr("js.controls.computer_hint"));
  // A draft keeps the SSH profile choice inside the remote row's meta column
  // as a native select below the name, so the New Session grid stays three
  // rows; a live session lists the profiles as radios below the row.
  const remoteCell = draft ? add(rights, "div", "cell") : undefined;
  const remote = row(remoteCell ?? rights, tr("js.controls.computer_remote"), "computerUseRemote", tr("js.controls.computer_remote_hint"));
  const profileLabel = tr("js.controls.computer_remote_profile");
  const picker = remoteCell ? add(remote.meta, "select", "select") : undefined;
  const profileGroup = picker ?? add(rights, "div", "sub");
  const profileList = picker ? undefined : profileGroup;
  profileGroup.setAttribute("aria-label", profileLabel);
  profileGroup.dataset.remoteProfiles = "1";
  if (profileList) profileList.setAttribute("role", "radiogroup");
  const placeholder = picker ? add(picker, "option", "option", profileLabel) : undefined;
  if (placeholder) {
    placeholder.value = "";
    placeholder.disabled = true;
  }
  const profiles = new Map<string, Row>();
  const choices = new Map<string, HTMLOptionElement>();
  // Grant surfaces stay outside agent DOM snapshots and synthetic clicks.
  const curlSub = add(rights, "div", "sub");
  curlSub.classList.add("d-sc-curl");
  curlSub.dataset.wsDomExclude = "1";
  curlSub.setAttribute("role", "group");
  curlSub.setAttribute("aria-label", tr("js.controls.curl_slots"));
  curlSub.hidden = true;
  const curlKeys = new Map<string, Row>();
  let curlDrawn = "";
  // Discard the disclosure and filter when slot support is lost.
  let curlView: ReturnType<typeof mountCurl> | undefined;
  let curlExpanded = false;
  let curlSharedOpen = false;
  // The grant needs a live session, so a draft never shows Hiring.
  const hiring = draft ? undefined : row(rights, tr("js.hire.root.title"), "hiring", tr("js.controls.hiring_hint"));

  const notice = add(root, "div", "notice");
  notice.setAttribute("role", "status");
  notice.setAttribute("aria-live", "polite");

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
  bind(remote, "computerUseRemote");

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
  profileList?.addEventListener("click", event => {
    const el = event.target instanceof Element ? event.target.closest<HTMLButtonElement>("[data-remote-profile]") : null;
    const name = el?.dataset.remoteProfile;
    if (!state || !el || el.disabled || !name || profiles.get(name)?.el !== el) return;
    if (name !== state.computerRemoteProfile) options.profile?.(name);
  }, { signal });
  if (picker) picker.addEventListener("change", () => {
    if (!state) return;
    const name = picker.value;
    if (!picker.disabled && name && name !== state.computerRemoteProfile && state.computerRemoteProfiles?.some(p => p.name === name)) {
      options.profile?.(name);
      return;
    }
    // A refused pick shows the current choice again.
    picker.value = pickedName(state);
  }, { signal });

  function show(el: HTMLElement, visible: boolean) {
    if (el.hidden === !visible) return;
    if (!visible) tips.dismiss(el);
    el.hidden = !visible;
    resized = true;
  }

  function text(el: HTMLElement, value: string) {
    if (el.textContent === value) return;
    el.textContent = value;
    resized = true;
  }

  function draw(target: Row, checked: boolean, disabled: boolean, hint: string, description: string) {
    const { el } = target;
    if (disabled || el.getAttribute("aria-checked") !== String(checked)) compacting.get(el)?.cancel();
    if (el.disabled !== disabled) el.disabled = disabled;
    if (target !== chat) attr(el, "aria-checked", String(checked));
    // Keep a short description for assistive technology when there is no
    // visible status. aria-describedby also reads a directly referenced hidden node.
    text(target.hint, hint || target.brief);
    show(target.hint, !!hint);
    target.tip.set(description);
    attr(target.tip.q, "aria-label", el.getAttribute("aria-label") + " · " + tr("js.lmenu.help"));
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
    help(head, label, (["wsflow", "vanilla"] as const).map(mode => modeTitle(mode) + " · " +
      tr(mode === "wsflow" ? "js.workflow.mode.wsflow.summary" : "js.workflow.mode.vanilla.summary")).join("\n"));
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
    hint.id = "d-sc-hint-" + ++hintId;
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
      const available = visible && !s.busy && !!options.workflow;
      const canHold = available && compacting.has(reset) && (s.workflowModeSessionOverride || !s.workflowModePlainFolder);
      text(hint, [s.workflowModePlainFolder ? plain : warning, canHold ? tr("js.hold.hint") : ""].filter(Boolean).join(" · "));
      function action(el: HTMLButtonElement, blocked: boolean) {
        const disabled = !available || blocked || !compacting.has(el);
        if (disabled || changed) compacting.get(el)?.cancel();
        if (el.disabled !== disabled) el.disabled = disabled;
        attr(el, "aria-describedby", hint.id);
      }
      for (const { el, mode } of choices) {
        attr(el, "aria-pressed", String(mode === active));
        action(el, (mode === "wsflow" && !!s.workflowModePlainFolder) || mode === active);
      }
      action(reset, !s.workflowModeSessionOverride);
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
      draw(toggle, s.workflowPreferSubagent === "on", disabled, "", description);
      const value = tr(s.workflowPreferSubagentWorkspace === "on" ? "js.dc.on" : "js.dc.off");
      const title = tr("js.lead.workflow_mode.default", value);
      text(reset, title);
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
    if (mode) drawMode ??= mountMode(workflow);
    if (posture) drawPosture ??= mountPosture(workflow);
    drawMode?.(s, mode);
    drawPosture?.(s, posture);
    return mode;
  }

  // Blocked actions use aria-disabled: a disabled button drops keyboard focus
  // while its own write is pending.
  function mountPrepare() {
    const label = tr("js.controls.prepare.title");
    const group = add(modes, "div", "prepare");
    modes.insertBefore(group, preRouter.wrap);
    group.dataset.control = "prepareMode";
    const head = add(group, "div", "workflow-heading");
    add(head, "span", "name", label);
    help(head, label, tr("js.controls.prepare.help"));
    const badge = add(head, "span", "workflow-override");
    badge.classList.add("d-sc-prepare-source");
    const bar = add(group, "div", "prepare-options");
    bar.setAttribute("role", "radiogroup");
    bar.setAttribute("aria-label", label);
    const foot = add(group, "div", "prepare-foot");
    const description = add(foot, "span", "hint");
    description.id = "d-sc-hint-" + ++hintId;
    bar.setAttribute("aria-describedby", description.id);
    const reset = button(foot, "workflow-reset", tr("js.controls.prepare.reset"));
    reset.dataset.prepareReset = "";
    const changed = add(group, "span", "hint", tr("js.controls.prepare.hint"));
    changed.setAttribute("role", "status");
    const blocked = () => !state?.prepare || state.busy || !!state.prepare.pending || !options.prepare;
    function choose(mode: PrepareMode) {
      if (!blocked() && mode !== state!.prepare!.mode) options.prepare!(mode);
    }
    const radios = prepareStages.map((stage, index) => {
      const el = button(bar, "prepare-option", tr(stage.label));
      el.dataset.prepareMode = stage.mode;
      el.setAttribute("role", "radio");
      el.addEventListener("click", () => choose(stage.mode), { signal });
      // Arrows, Home and End move focus and check, as in a native radio group.
      el.addEventListener("keydown", e => {
        if (e.altKey || e.ctrlKey || e.metaKey) return;
        const last = prepareStages.length - 1;
        const next = e.key === "ArrowRight" || e.key === "ArrowDown" ? (index === last ? 0 : index + 1)
          : e.key === "ArrowLeft" || e.key === "ArrowUp" ? (index === 0 ? last : index - 1)
          : e.key === "Home" ? 0 : e.key === "End" ? last : -1;
        if (next < 0) return;
        e.preventDefault();
        e.stopPropagation();
        const target = radios[next];
        if (!target || blocked()) return;
        target.el.focus();
        choose(target.mode);
      }, { signal });
      return { el, mode: stage.mode };
    });
    reset.addEventListener("click", () => {
      if (!blocked() && state!.prepare!.overridden) options.prepare!("");
    }, { signal });
    return (s: PanelState, visible: boolean) => {
      show(group, visible);
      const prepare = s.prepare;
      if (!visible || !prepare) return;
      text(badge, prepare.overridden ? tr("js.controls.prepare.overridden") : tr("js.controls.prepare.inherited"));
      attr(badge, "data-overridden", String(Number(prepare.overridden)));
      const disabled = String(blocked());
      for (const { el, mode } of radios) {
        attr(el, "aria-checked", String(mode === prepare.mode));
        attr(el, "tabindex", mode === prepare.mode ? "0" : "-1");
        attr(el, "aria-disabled", disabled);
      }
      text(description, tr(prepareStages.find(stage => stage.mode === prepare.mode)?.description ?? ""));
      attr(reset, "aria-disabled", disabled);
      // A finished reset hides its own button; keep the keyboard in the group.
      if (!prepare.overridden && root.ownerDocument.activeElement === reset) {
        radios.find(radio => radio.mode === prepare.mode)?.el.focus();
      }
      show(reset, prepare.overridden);
      show(changed, !!prepare.changed);
    };
  }

  let drawPrepareGroup: ReturnType<typeof mountPrepare> | undefined;

  // A draft has no live session to write to.
  function drawPrepare(s: PanelState) {
    const visible = !draft && s.capable && !!s.prepare;
    if (visible) drawPrepareGroup ??= mountPrepare();
    drawPrepareGroup?.(s, visible);
  }

  function drawPlugins(s: PanelState) {
    const selected = selection(s.extChat);
    const empty = !selected.size && !s.plugins.length;
    if (empty) expanded = false;
    draw(chat, false, empty, empty ? tr("js.lead.ext_chat.empty") : "", tr("js.lead.ext_chat.hint"));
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
      target.tip.hide();
      target.wrap.remove();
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
      if (cursor !== target.wrap) list.insertBefore(target.wrap, cursor);
      cursor = target.wrap.nextElementSibling;
      text(target.name, name);
      attr(target.el, "aria-label", name);
      const status = plugin?.status;
      const hint = !plugin ? tr("js.lead.ext_chat.status.unavailable")
        : status === "stopped" ? tr("js.lead.ext_chat.status.stopped")
        : status && status !== "ready" ? status : "";
      draw(target, selected.has(id), s.busy, hint, id);
    }
  }

  // Offered profiles plus a bound one that disappeared, so the grant it still
  // names stays visible. A choice is never moved to another profile here.
  function drawProfiles(s: PanelState, visible: boolean) {
    const offered = s.computerRemoteProfiles ?? [];
    const bound = s.computerUseRemote ? s.computerRemoteProfile || "" : "";
    const items: { name: string; profile?: RemoteProfile }[] = offered.map(p => ({ name: p.name, profile: p }));
    if (bound && !offered.some(p => p.name === bound)) items.push({ name: bound });
    const shown = visible && items.length > 0;
    // Picking only selects; a profile change on a live grant is one write.
    const locked = s.busy || s.computerRemoteSupported !== true;
    const names = new Set(shown ? items.map(item => item.name) : []);
    if (picker) return drawPicker(picker, s, items, names, locked);
    if (!profileList) return;
    show(profileList, shown);
    for (const [name, target] of profiles) {
      if (names.has(name)) continue;
      target.tip.hide();
      target.wrap.remove();
      profiles.delete(name);
      resized = true;
    }
    if (!shown) return;
    let cursor = profileList.firstElementChild;
    for (const { name, profile } of items) {
      let target = profiles.get(name);
      if (!target) {
        target = row(profileList, name, undefined, "", "radio");
        target.el.dataset.remoteProfile = name;
        profiles.set(name, target);
        resized = true;
      }
      if (cursor !== target.wrap) profileList.insertBefore(target.wrap, cursor);
      cursor = target.wrap.nextElementSibling;
      const where = profile ? [profile.host, profile.os].filter(Boolean).join(" · ") : tr("js.controls.computer_remote_gone");
      draw(target, name === (s.computerRemoteProfile || ""), locked || !profile, where, [name, where].filter(Boolean).join(" · "));
    }
  }

  // The shown choice: the pending or bound profile when it is listed, else
  // the no-choice placeholder.
  function pickedName(s: PanelState) {
    const name = s.computerRemoteProfile || "";
    return choices.has(name) ? name : "";
  }

  // Zero items hide the select so the remote row's setup hint shows instead.
  function drawPicker(select: HTMLSelectElement, s: PanelState, items: { name: string; profile?: RemoteProfile }[],
    names: Set<string>, locked: boolean) {
    const shown = names.size > 0;
    show(select, shown);
    if (shown) show(remote.hint, false);
    if (remoteCell) attr(remoteCell, "data-picker", String(Number(shown)));
    for (const [name, option] of choices) {
      if (names.has(name)) continue;
      option.remove();
      choices.delete(name);
      resized = true;
    }
    if (!shown) return;
    if (select.disabled !== locked) select.disabled = locked;
    let cursor = placeholder?.nextElementSibling ?? null;
    for (const { name, profile } of items) {
      let option = choices.get(name);
      if (!option) {
        option = add(select, "option", "option");
        option.value = name;
        option.dataset.remoteProfile = name;
        choices.set(name, option);
        resized = true;
      }
      if (cursor !== option) select.insertBefore(option, cursor);
      cursor = option.nextElementSibling;
      const where = profile ? [profile.host, profile.os].filter(Boolean).join(" · ") : tr("js.controls.computer_remote_gone");
      text(option, [name, where].filter(Boolean).join(" · "));
      if (option.disabled !== !profile) option.disabled = !profile;
    }
    const picked = pickedName(s);
    if (select.value !== picked) select.value = picked;
    const label = (picked ? choices.get(picked)?.textContent : "") || profileLabel;
    attr(select, "title", label);
  }

  // The skeleton outlives redraws so the filter keeps focus and IME state.
  function mountCurl() {
    const events = new AbortController();
    const signal = events.signal;
    function describe(toggle: HTMLButtonElement, description: string) {
      const hint = add(curlSub, "span", "hint", description);
      hint.id = "d-sc-hint-" + ++hintId;
      hint.hidden = true;
      toggle.setAttribute("aria-describedby", hint.id);
    }
    add(curlSub, "span", "name", tr("js.controls.curl_slots"));
    const readOnly = add(curlSub, "span", "hint", tr("js.controls.curl_read_only"));
    const bar = add(curlSub, "div", "curl-bar");
    const expand = button(bar, "curl-expand");
    describe(expand, tr("js.controls.curl_new_slots"));
    add(expand, "span", "curl-chevron").setAttribute("aria-hidden", "true");
    const counts = add(expand, "span", "curl-counts");
    const missing = add(expand, "span", "curl-missing");
    const store = button(bar, "curl-store", tr("js.controls.curl_manage_store"));
    store.dataset.curlStore = "";
    store.setAttribute("data-ws-dom-exclude", "1");
    const status = add(curlSub, "div", "curl-status");
    const body = add(curlSub, "div", "curl-body");
    const filter = add(body, "input", "curl-filter");
    filter.type = "search";
    filter.placeholder = tr("js.controls.curl_filter");
    filter.setAttribute("aria-label", filter.placeholder);
    filter.setAttribute("autocomplete", "off");
    const list = add(body, "div", "curl-list");
    list.setAttribute("role", "group");
    list.setAttribute("aria-label", tr("js.controls.curl_explicit"));
    const noMatch = add(body, "div", "curl-nomatch", tr("js.controls.curl_no_match"));
    noMatch.setAttribute("role", "status");
    const sharedToggle = button(body, "curl-shared-toggle");
    describe(sharedToggle, tr("js.controls.curl_shared_title"));
    add(sharedToggle, "span", "curl-chevron").setAttribute("aria-hidden", "true");
    const sharedCount = add(sharedToggle, "span", "curl-counts");
    const shared = add(body, "div", "curl-shared");
    const collisions = add(curlSub, "div", "curl-collisions");
    const searchable = new Map<string, string>();

    function sync() {
      show(body, curlExpanded && !expand.hidden);
      attr(expand, "aria-expanded", String(curlExpanded));
      attr(sharedToggle, "aria-expanded", String(curlSharedOpen));
      show(shared, curlSharedOpen || !!sharedToggle.hidden);
      const query = filter.hidden ? "" : (filter.value || "").trim().toLowerCase();
      let matched = 0;
      for (const [id, target] of curlKeys) {
        const hit = !query || !!searchable.get(id)?.includes(query);
        if (hit) matched++;
        show(target.wrap, hit);
      }
      show(noMatch, !!query && !matched);
    }
    function resize() {
      if (!resized) return;
      resized = false;
      options.resize?.();
    }
    expand.addEventListener("click", () => { curlExpanded = !curlExpanded; sync(); resize(); }, { signal });
    sharedToggle.addEventListener("click", () => { curlSharedOpen = !curlSharedOpen; sync(); resize(); }, { signal });
    filter.addEventListener("input", () => { sync(); resize(); }, { signal });
    function clearFilter() {
      if (!filter.value) return false;
      filter.value = "";
      sync();
      resize();
      return true;
    }
    // Rail and New Session consume Escape in window capture. The composer
    // also handles it here when the search input has focus.
    filter.addEventListener("keydown", e => {
      if (e.key !== "Escape" || e.defaultPrevented || !clearFilter()) return;
      e.preventDefault();
      e.stopPropagation();
    }, { signal });
    return { dispose: () => events.abort(), clearFilter, readOnly, expand, counts, missing, status, filter, list, sharedToggle, sharedCount, shared, collisions, searchable, sync };
  }

  function drawCurl(s: PanelState) {
    show(curlSub, s.curlSlotsSupported);
    if (!s.curlSlotsSupported) {
      if (curlView) {
        curlView.dispose();
        curlSub.replaceChildren();
        curlKeys.clear();
        curlView = undefined;
        curlDrawn = "";
        curlExpanded = false;
        curlSharedOpen = false;
      }
      return;
    }
    const slots = s.curlSlots ?? [];
    const held = selection(s.curlSlotGrants ?? []);
    const status = s.curlSlotsStatus ?? "idle";
    const disabled = s.busy;
    // Rebuild only when the inputs change so focus survives polling redraws.
    const view = curlView ??= mountCurl();
    show(view.readOnly, !!s.readOnly);
    const key = JSON.stringify([status, slots, [...held], disabled]);
    if (key === curlDrawn) return;
    const focused = (curlSub.ownerDocument.activeElement as HTMLElement | null)?.dataset?.curlSlot;
    curlDrawn = key;
    tips.dismiss(curlSub);
    curlKeys.clear();
    view.searchable.clear();
    view.list.replaceChildren();
    view.shared.replaceChildren();
    view.status.replaceChildren();
    view.collisions.replaceChildren();
    resized = true;
    const shared = slots.filter(x => x.visibility === "default-shared");
    const explicit = slots.filter(explicitSlot);
    // Shared slots already appear in the automatic group. Incomplete
    // private entries still need a revoke-only row for any held grant.
    const known = new Set([...explicit, ...shared].map(x => x.id));
    const granted = explicit.filter(x => held.has(x.id));

    const rows: [string, CurlSlot | undefined][] = [
      ...explicit.map(x => [x.id, x] as [string, CurlSlot]),
      // A held grant the list no longer offers stays visible so it can be revoked.
      ...(status === "ready" ? [...held].filter(id => !known.has(id)).map(id => [id, undefined] as [string, undefined]) : []),
    ];
    for (const [id, x] of rows) {
      const t = x ? curlTarget(x) : undefined;
      const label = t ? t.host + (t.path !== "/" ? t.path.replace(/\/$/, "") : "") : id;
      const target = row(view.list, label);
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
        x.linked_provider ? tr("js.controls.curl_linked") : "",
        x.git_host ? tr("js.controls.curl_git_host", x.git_host) : "",
        x.alias ? tr("js.controls.curl_alias", x.alias) : "",
        x.allow_http_plaintext ? tr("js.controls.curl_http") : "",
      ].filter(Boolean).join(" · ") : tr("js.controls.curl_slot_missing");
      const on = held.has(id);
      // A missing slot can only be revoked; it is never re-granted here.
      target.el.setAttribute("aria-label", label + " · " + (x?.slot ?? id));
      draw(target, on, disabled || (!x && !on), hints, id);
      curlKeys.set(id, target);
      view.searchable.set(id, [label, x?.slot ?? id, x?.alias ?? "", x?.git_host ?? ""].join("\n").toLowerCase());
    }

    // An unread list (no permission yet) offers nothing, like a failed read.
    const unread = status === "loading" ? "js.controls.curl_loading"
      : status !== "ready" ? "js.controls.curl_unavailable" : "";
    if (unread) {
      const hint = add(view.status, "div", "curl-empty", tr(unread));
      if (status === "error") hint.setAttribute("role", "status");
    } else if (!rows.length) add(view.list, "div", "curl-empty", tr("js.controls.curl_explicit_none"));

    for (const x of shared) {
      const t = curlTarget(x);
      add(view.shared, "div", "curl-chip",
        t.host + " · " + (x.linked_provider ? tr("js.controls.curl_linked") : x.slot));
    }
    if (!shared.length && status === "ready") add(view.shared, "div", "curl-empty", tr("js.controls.curl_shared_none"));

    const gone = rows.filter(([, x]) => !x).length;
    const countable = status === "ready" || rows.length > 0;
    show(view.expand, countable);
    text(view.counts, tr("js.controls.curl_counts", granted.length + gone, rows.length, shared.length));
    show(view.missing, gone > 0);
    text(view.missing, gone ? tr("js.controls.curl_missing", gone) : "");
    const filtering = explicit.length >= 6;
    if (!filtering) view.filter.value = "";
    show(view.filter, filtering);
    show(view.sharedToggle, shared.length > 0);
    text(view.sharedCount, tr("js.controls.curl_shared") + " · " + shared.length);
    view.sync();

    for (const group of curlCollisions([...shared, ...granted])) {
      const [first] = group;
      const last = group.at(-1);
      if (!first || !last) continue;
      const box = add(view.collisions, "div", "curl-collide");
      box.setAttribute("role", "status");
      add(box, "b", "curl-collide-title", tr("js.controls.curl_collision", curlTarget(first).host, group.length,
        group.map(x => x.slot).join(", ")));
      add(box, "span", "curl-collide-fix", tr("js.controls.curl_collision_fix", last.slot));
    }
    if (focused) {
      const target = curlKeys.get(focused);
      if (target && !target.el.disabled) target.el.focus({ preventScroll: true });
    }
  }

  // Pending badges describe individual changes. Stopping affects the entire
  // session, so only the first pending change offers the action.
  function restart(key: RestartKey, target: Row) {
    const band = add(rights, "div", "restart");
    target.wrap.after(band);
    const badge = add(band, "span", "badge", tr("js.dc.pending.badge"));
    return { key, band, badge };
  }
  function mountRestarts() {
    const bands = [
      restart("dashboardControl", dashboard), restart("convHistory", history),
      restart("extChat", chat), restart("computerUse", computer), restart("computerUseRemote", remote),
    ];
    const label = tr("js.dc.stop_now");
    const stop = button(rights, "stop", label);
    let key: RestartKey | undefined;
    function confirm(held: boolean) {
      if (key && !stop.disabled && state?.pending?.includes(key) && (held || state.safeStop)) options.stop?.(key, held);
    }
    const controller = holds?.attach(stop, {
      shouldHold: () => !state?.safeStop,
      onConfirm: (_, held) => confirm(held),
    });
    if (!controller) stop.addEventListener("click", () => confirm(false), { signal });
    return {
      controller,
      update(s: PanelState, revised: boolean) {
        const first = bands.find(item => s.pending?.includes(item.key));
        const safe = !!s.safeStop;
        const disabled = !first || !options.stop || s.busy || (!safe && !controller);
        if (revised || key !== first?.key || stop.dataset.safe !== String(Number(safe)) || stop.disabled !== disabled) {
          controller?.cancel();
          key = first?.key;
          if (first) {
            if (stop.parentNode !== first.band) first.band.appendChild(stop);
            attr(stop, "data-stop", first.key);
          } else stop.removeAttribute("data-stop");
          stop.disabled = disabled;
          attr(stop, "data-safe", String(Number(safe)));
          text(stop, safe || disabled ? label : label + " · " + tr("js.hold.hint"));
          controller?.sync();
        }
        show(stop, !!first && !!options.stop);
        for (const item of bands) {
          const pending = !!s.pending?.includes(item.key);
          show(item.band, pending);
          if (pending) attr(item.badge, "data-restart", item.key);
          else if (item.badge.hasAttribute("data-restart")) item.badge.removeAttribute("data-restart");
        }
      },
    };
  }
  const restarts = draft ? undefined : mountRestarts();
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
    drawPrepare(s);
    show(none, !on && !preRouterOn && !workflowMode);
    show(boardChip, on);
    show(sidecarChip, on && s.whiteboardSidecar);
    if (preRouterOn && !preRouterChip) {
      preRouterChip = add(chips, "span", "chip", tr("js.controls.pre_router"));
      resized = true;
    }
    if (preRouterChip) show(preRouterChip, preRouterOn);
    const remoteShown = remoteVisible(s);
    // The meter counts the permission rows this surface shows.
    const meterRows = visiblePermissionKeys(s, !draft).length;
    const n = permissionCount(s, !draft);
    while (segments.length < meterRows) segments.push(add(meter, "i", "segment"));
    while (segments.length > meterRows) segments.pop()?.remove();
    text(count, n + " / " + segments.length);
    text(total, String(segments.length));
    segments.forEach((segment, i) => segment.classList.toggle("is-on", i < n));

    show(unavailable, !s.capable);
    show(board.wrap, s.capable);
    show(preRouter.wrap, s.capable && s.preRouterSupported);
    draw(preRouter, s.userMessagePreRouter, s.busy || !s.preRouterSupported, "", tr("js.controls.pre_router_hint"));
    const holdHint = tr(on ? "js.wbonly.off.title" : "js.wbonly.on.title");
    draw(board, on, boardDisabled, draft || boardDisabled ? "" : holdHint, tr("js.lead.wb_only.hint"));
    show(sub, on);
    // Hiding the parent only hides the row by inheritance, so disable it too.
    const sidecarDisabled = !on || s.busy || !s.sidecarSupported || s.sidecarBusy || (!draft && !compacting.has(sidecar.el));
    const sidecarHint = !s.sidecarSupported ? unsupported : s.sidecarBusy ? tr("js.controls.sidecar_busy")
      : draft || sidecarDisabled ? "" : tr("js.hold.hint");
    draw(sidecar, on && s.whiteboardSidecar, sidecarDisabled, sidecarHint, tr("js.controls.sidecar_hint"));
    draw(dashboard, s.dashboardControl, s.busy || !s.dashboardSupported, s.dashboardSupported ? "" : unsupported, tr("js.dc.desc"));
    draw(history, s.convHistory, s.busy, "", tr("js.lead.conv_history.hint"));
    drawPlugins(s);
    const readOnly = s.readOnly ? tr("js.computer_use.read_only") : "";
    const computerHint = !s.computerSupported ? unsupported : readOnly;
    // With a remote row beside it, the local row names its own target.
    const computerName = tr(remoteShown ? "js.controls.computer_local" : "js.computer_use.title");
    text(computer.name, computerName);
    attr(computer.el, "aria-label", computerName);
    computer.brief = tr(remoteShown ? "js.controls.computer_local_hint" : "js.controls.computer_hint");
    draw(computer, s.computerUse, s.busy || !s.computerSupported,
      computerHint, tr("js.computer_use.hint"));
    show(remote.wrap, remoteShown);
    if (remoteCell) show(remoteCell, remoteShown);
    const choice = remoteChoice(s);
    const remoteOn = !!s.computerUseRemote;
    const offered = s.computerRemoteProfiles?.length ?? 0;
    // Turning on needs support and an offered profile; a grant that is on can
    // always be turned off, even when its profile or support disappeared.
    const remoteHint = remoteOn
      ? (!choice ? tr("js.controls.computer_remote_missing", s.computerRemoteProfile || "")
        : readOnly || (s.computerUse ? tr("js.controls.computer_target") : ""))
      : s.computerRemoteSupported !== true ? unsupported
      : !offered ? tr("js.controls.computer_remote_setup")
      : !choice ? tr("js.controls.computer_remote_pick") : readOnly;
    draw(remote, remoteOn, s.busy || (!remoteOn && (s.computerRemoteSupported !== true || !choice)),
      remoteHint, tr("js.controls.computer_remote_desc"));
    drawProfiles(s, remoteShown);
    drawCurl(s);
    if (hiring) {
      const hiringHint = s.hiringDisabled ? s.hiringReason || tr("js.hire.root.lock.unknown") : "";
      draw(hiring, s.hiring, s.busy || s.hiringDisabled,
        hiringHint, tr("js.hire.root.desc"));
    }
    restarts?.update(s, revised);
    text(notice, s.notice || "");
    if (resized) {
      resized = false;
      options.resize?.();
    }
  }

  return {
    update,
    back() {
      return !signal.aborted && (tips.dismiss(root) || !!curlView?.clearFilter());
    },
    focus() {
      if (!signal.aborted) (root.querySelector<HTMLButtonElement>("[data-control]:enabled") ?? close).focus();
    },
    destroy() {
      listeners.abort();
      curlView?.dispose();
      boardHold?.destroy();
      for (const hold of compacting.values()) hold.destroy();
      compacting.clear();
      restarts?.controller?.destroy();
      tips.dismiss(root);
      plugins.clear();
      profiles.clear();
      choices.clear();
      state = undefined;
      root.remove();
    },
  };
}
