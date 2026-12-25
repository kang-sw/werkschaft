import { holdConfirm } from "./hold-confirm.ts";
import type { ControlKey, ControlPlugin, ControlsPanel, PanelOptions, PanelState, RemoteProfile, RestartKey, Selections } from "./session-controls.ts";

const permissionKeys = ["dashboardControl", "convHistory", "extChat", "computerUse", "computerUseRemote", "curlAccess", "hiring"] as const;
type PermissionKey = typeof permissionKeys[number];

// The permission rows a surface shows, in row order: the remote row only when
// remoteVisible, and Hiring only on a live session.
function visiblePermissionKeys(s: PanelState, includeHiring = true): PermissionKey[] {
  return permissionKeys.filter(key => key === "computerUseRemote" ? remoteVisible(s) : includeHiring || key !== "hiring");
}

// An enabled remote grant always shows its row, so counting it never exceeds
// the visible rows.
export function permissionCount(s: Selections, includeHiring = true): number {
  return permissionKeys.reduce((count, key) => count
    + Number((includeHiring || key !== "hiring") && (key === "extChat" ? s.extChat.length > 0 : !!s[key])), 0);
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

function attr(el: HTMLElement, name: string, value: string) {
  if (el.getAttribute(name) !== value) el.setAttribute(name, value);
}

function row(parent: HTMLElement, label: string, key?: ControlKey, kind = key === "extChat" ? "disclosure" : "switch") {
  const el = button(parent, "row");
  if (key) el.dataset.control = key;
  if (kind !== "disclosure") el.setAttribute("role", kind);
  el.setAttribute("aria-label", label);
  const meta = add(el, "span", "meta");
  const name = add(meta, "span", "name", label);
  const hint = add(meta, "span", "hint");
  const indicator = add(el, "span", kind);
  indicator.setAttribute("aria-hidden", "true");
  return { el, name, hint, indicator };
}

type Row = ReturnType<typeof row>;

function column(parent: HTMLElement, label: string, note: string) {
  const col = add(parent, "section", "column");
  col.setAttribute("aria-label", label);
  const head = add(col, "div", "heading");
  const name = add(head, "span", "title", label);
  add(head, "span", "note", note);
  return { col, name };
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
  // One segment per visible permission row; update() resizes it.
  const segments: HTMLElement[] = [];

  const columns = add(root, "div", "columns");
  const modes = column(columns, tr("js.controls.modes"), tr("js.controls.remember")).col;
  const unsupported = tr("js.controls.unsupported");
  const unavailable = add(modes, "div", "unavailable", unsupported);
  const board = row(modes, tr("js.controls.whiteboard"), "whiteboardOnly");
  const sub = add(modes, "div", "sub");
  const sidecar = row(sub, tr("js.router.board"), "whiteboardSidecar");
  const preRouter = row(modes, tr("js.controls.pre_router"), "userMessagePreRouter");
  preRouter.el.classList.add("d-sc-pre-router");

  const rightsColumn = column(columns, permissions, tr("js.controls.reset"));
  const rights = rightsColumn.col;
  const total = add(rightsColumn.name, "span", "total");
  const dashboard = row(rights, tr("js.dc.short"), "dashboardControl");
  const history = row(rights, tr("js.controls.history"), "convHistory");
  const chat = row(rights, tr("js.lead.ext_chat"), "extChat");
  const list = add(rights, "div", "sub");
  list.setAttribute("role", "group");
  list.setAttribute("aria-label", tr("js.lead.ext_chat"));
  const plugins = new Map<string, Row>();
  const computer = row(rights, tr("js.computer_use.title"), "computerUse");
  // A draft keeps the SSH profile choice inside the remote cell as a native
  // select over the hint line, so the New Session grid stays three rows; a
  // live session lists the profiles as radios below the row.
  const remoteCell = draft ? add(rights, "div", "cell") : undefined;
  const remote = row(remoteCell ?? rights, tr("js.controls.computer_remote"), "computerUseRemote");
  const profileLabel = tr("js.controls.computer_remote_profile");
  const picker = remoteCell ? add(remoteCell, "select", "select") : undefined;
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
  const curl = row(rights, tr("js.controls.curl"), "curlAccess");
  // The grant needs a live session, so a draft never shows Hiring.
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
  if (draft) bind(board, "whiteboardOnly");
  bind(sidecar, "whiteboardSidecar");
  bind(preRouter, "userMessagePreRouter");
  bind(dashboard, "dashboardControl");
  bind(history, "convHistory");
  bind(computer, "computerUse");
  bind(remote, "computerUseRemote");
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
      target.el.remove();
      profiles.delete(name);
      resized = true;
    }
    if (!shown) return;
    let cursor = profileList.firstElementChild;
    for (const { name, profile } of items) {
      let target = profiles.get(name);
      if (!target) {
        target = row(profileList, name, undefined, "radio");
        target.el.dataset.remoteProfile = name;
        profiles.set(name, target);
        resized = true;
      }
      if (cursor !== target.el) profileList.insertBefore(target.el, cursor);
      cursor = target.el.nextElementSibling;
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
    restart("extChat", chat), restart("computerUse", computer), restart("computerUseRemote", remote),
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
    show(root, true);
    show(none, !on && !preRouterOn);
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
    show(board.el, s.capable);
    show(preRouter.el, s.capable && s.preRouterSupported);
    draw(preRouter, s.userMessagePreRouter, s.busy || !s.preRouterSupported,
      tr("js.controls.pre_router_hint"), tr("js.controls.pre_router_hint"));
    const holdHint = tr(on ? "js.wbonly.off.title" : "js.wbonly.on.title");
    draw(board, on, boardDisabled, draft ? tr("js.controls.whiteboard_hint") : holdHint,
      draft ? tr("js.lead.wb_only.hint") : holdHint);
    show(sub, on);
    draw(sidecar, on && s.whiteboardSidecar, !on || s.busy || !s.sidecarSupported || s.sidecarBusy,
      !s.sidecarSupported ? unsupported : tr(s.sidecarBusy ? "js.controls.sidecar_busy" : "js.controls.sidecar_hint"));
    draw(dashboard, s.dashboardControl, s.busy || !s.dashboardSupported,
      s.dashboardSupported ? tr("js.controls.dashboard_hint") : unsupported,
      s.dashboardSupported ? tr("js.dc.desc") : unsupported);
    draw(history, s.convHistory, s.busy, tr("js.controls.history_hint"), tr("js.lead.conv_history.hint"));
    drawPlugins(s);
    const readOnly = s.readOnly ? tr("js.computer_use.read_only") : "";
    const computerHint = !s.computerSupported ? unsupported : readOnly;
    // With a remote row beside it, the local row names its own target.
    const computerName = tr(remoteShown ? "js.controls.computer_local" : "js.computer_use.title");
    text(computer.name, computerName);
    attr(computer.el, "aria-label", computerName);
    draw(computer, s.computerUse, s.busy || !s.computerSupported,
      computerHint || tr(remoteShown ? "js.controls.computer_local_hint" : "js.controls.computer_hint"),
      computerHint || tr("js.computer_use.hint"));
    show(remote.el, remoteShown);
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
      remoteHint || tr("js.controls.computer_remote_hint"), remoteHint || tr("js.controls.computer_remote_desc"));
    drawProfiles(s, remoteShown);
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
      for (const item of restarts) item.controller?.destroy();
      plugins.clear();
      profiles.clear();
      choices.clear();
      state = undefined;
      root.remove();
    },
  };
}
