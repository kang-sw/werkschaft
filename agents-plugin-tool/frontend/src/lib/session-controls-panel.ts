import { COMPACTION_HOLD_MS, holdConfirm, type HoldController } from "./hold-confirm.ts";
import type { ControlKey, ControlPlugin, ControlsPanel, PanelOptions, PanelState, RestartKey, Selections } from "./session-controls.ts";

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
  add(head, "span", "note", note);
  return col;
}

function selection(ids: readonly string[]) {
  return new Set(ids.map(id => id.trim()).filter(Boolean));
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
  const modes = column(columns, tr("js.controls.modes"), tr("js.controls.remember"));
  const unsupported = tr("js.controls.unsupported");
  const unavailable = add(modes, "div", "unavailable", unsupported);
  const board = row(modes, tr("js.controls.whiteboard"), "whiteboardOnly");
  const sub = add(modes, "div", "sub");
  const sidecar = row(sub, tr("js.router.board"), "whiteboardSidecar");
  const preRouter = row(modes, tr("js.controls.pre_router"), "userMessagePreRouter");
  preRouter.el.classList.add("d-sc-pre-router");

  const rights = column(columns, permissions, tr("js.controls.reset"), permissionKeys.length);
  const dashboard = row(rights, tr("js.dc.short"), "dashboardControl");
  const history = row(rights, tr("js.controls.history"), "convHistory");
  const chat = row(rights, tr("js.lead.ext_chat"), "extChat");
  const list = add(rights, "div", "sub");
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", tr("js.lead.ext_chat"));
  const plugins = new Map<string, Row>();
  const computer = row(rights, tr("js.computer_use.title"), "computerUse");
  const curl = row(rights, tr("js.controls.curl"), "curlAccess");
  const hiring = draft ? undefined : row(rights, tr("js.hire.root.title"), "hiring");

  const notice = add(root, "div", "notice");
  notice.setAttribute("role", "status");
  notice.setAttribute("aria-live", "polite");
  const footer = add(root, "div", "footer");
  add(footer, "span", "reminder", tr("js.controls.footer_modes"));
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
  const compacting = new Map<HTMLButtonElement, HoldController>();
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
  bind(curl, "curlAccess");
  if (hiring) bind(hiring, "hiring");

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
    show(none, !on && !preRouterOn);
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
      curlHint || tr("js.controls.curl_hint"), curlHint || tr("js.controls.curl_desc"));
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
