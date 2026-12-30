// Home and Settings own provider cards and sign-in. The installer owns only
// its action controls, one dialog and a visible-only status request.
type Surface = "home" | "settings";
type Operation = "install" | "cancel" | "rescan";
type Translate = (key: string, ...args: string[]) => string;

interface Preview {
  can_run: boolean;
  host_os: string;
  shell: string;
  command: string;
}

interface Attempt {
  attempt: string;
  state: "starting" | "running" | "cancelling" | "failed" | "cancelled" | "succeeded";
  reason: string;
  elapsed_ms: number;
  log_tail: string;
}

interface Provider {
  harness: string;
  available: boolean;
  binary_source?: string;
  binary_path?: string;
  binary_error?: string;
  configured_override?: string;
  discovered_binaries?: unknown[];
  version?: string;
  install?: Preview;
  install_attempt?: Attempt;
}

interface Options {
  t: Translate;
  local: boolean;
  seen(): boolean;
  onProviders(items: Provider[]): void;
  onSignIn(name: string): void;
}

function active(a?: Attempt) {
  return a?.state === "starting" || a?.state === "running" || a?.state === "cancelling";
}

// A status request in the parent can predate a POST or a later poll. Attempt
// numbers increase on this daemon. Never move one attempt back across a phase.
function older(a: Attempt, prev: Attempt) {
  if (a.attempt !== prev.attempt) return Number(a.attempt) < Number(prev.attempt);
  if (!active(prev)) return active(a);
  if (!active(a)) return false;
  if (prev.state === "cancelling" && a.state !== prev.state) return true;
  if (prev.state === "running" && a.state === "starting") return true;
  return a.state === prev.state && a.elapsed_ms < prev.elapsed_ms;
}

function clock(ms: number) {
  const seconds = Math.floor(ms / 1000);
  return [Math.floor(seconds / 60), seconds % 60].map(n => String(n).padStart(2, "0")).join(":");
}

function host(info: Preview) {
  switch (info.host_os) {
    case "darwin": return "macOS";
    case "windows": return "Windows";
    case "linux": return "Linux";
    default: return info.host_os;
  }
}

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string) {
  const node = document.createElement(tag);
  node.className = cls;
  if (text !== undefined) node.textContent = text;
  return node;
}

function button(cls: string, label: string, action: () => void) {
  const node = el("button", cls, label);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}

function command(info: Preview) {
  const box = el("div", "ws-install-command");
  const code = el("code", "", info.command);
  code.tabIndex = 0;
  const shell = info.shell === "powershell" ? "PowerShell" : info.shell;
  box.append(el("div", "ws-install-shell", host(info) + " · " + shell), code);
  return box;
}

function copyButton(t: Translate, cls: string, info: Preview, remote = false) {
  const label = remote ? t("js.harness_install.copy_host", host(info)) : t("js.harness_install.copy");
  const copy = button(cls, label, async () => {
    try {
      await navigator.clipboard.writeText(info.command);
    } catch {
      // Insecure LAN contexts may have no Clipboard API. Keep a selectable
      // command in the same surface if the browser also refuses legacy copy.
      if (!copy.isConnected) return;
      const input = el("textarea", "ws-install-clipboard");
      input.value = info.command;
      input.readOnly = true;
      copy.after(input);
      input.select();
      let copied = false;
      try { copied = document.execCommand("copy"); } catch { /* manual copy below */ }
      input.remove();
      copy.focus({ preventScroll: true });
      if (!copied) {
        copy.textContent = t("js.harness_install.copy_failed");
        if (remote || !copy.closest("dialog")) {
          copy.after(command(info));
          copy.disabled = true;
        }
        return;
      }
    }
    copy.textContent = t("js.harness_install.copied");
  });
  copy.title = info.command;
  return copy;
}

function failure(t: Translate, reason: string) {
  switch (reason) {
    case "network": return t("js.harness_install.network");
    case "prompt_required": return t("js.harness_install.prompt_required");
    case "timeout": return t("js.harness_install.timeout");
    default: return t("js.harness_install.install_failed");
  }
}

export function create({ t, local, seen, onProviders, onSignIn }: Options) {
  let providers: Provider[] = [];
  let disposed = false;
  let legacy = false;
  let conflict = false;
  let busyError = false;
  let pending: Operation | undefined;
  let error = "";
  let pollError = "";
  let timer: number | undefined;
  let poll: AbortController | undefined;
  const lifetime = new AbortController();
  const cards = new Map<string, { slot: WeakRef<HTMLElement>; title: string; surface: Surface }>();
  let modal: {
    name: string;
    title: string;
    surface: Surface;
    dialog: HTMLDialogElement;
    opener: WeakRef<HTMLButtonElement>;
    key: string;
  } | undefined;

  const find = (name: string) => providers.find(p => p.harness === name);
  const allowed = (p?: Provider) => local && !legacy && p?.install?.can_run === true;
  const attempt = (p: Provider) => allowed(p) ? p.install_attempt : undefined;
  const running = () => providers.some(p => active(attempt(p)));
  const locked = () => conflict || running() || pending === "install";
  const visible = () => !disposed && !document.hidden && seen();

  function stopPoll() {
    window.clearTimeout(timer);
    timer = undefined;
    poll?.abort();
    poll = undefined;
  }

  function schedule(immediate = false) {
    if (!visible() || pending || !(running() || conflict)) {
      stopPoll();
      return;
    }
    if (poll) return;
    if (immediate) {
      window.clearTimeout(timer);
      timer = undefined;
      void refresh();
    } else if (timer === undefined) {
      timer = window.setTimeout(() => {
        timer = undefined;
        void refresh();
      }, 650);
    }
  }

  function visibility() {
    if (!document.hidden && !seen()) close();
    schedule(timer === undefined);
  }

  // Keep log/elapsed-only changes out of parent renders, including a Settings
  // binary path draft and an in-progress Home sign-in.
  function sync(items: Provider[], notify = false, rescan = false) {
    if (disposed) return;
    const next = items.map(item => {
      const prev = find(item.harness);
      if (!prev || !allowed(item)) return item;
      const a = attempt(item), last = attempt(prev);
      if (last && (a ? older(a, last) : !notify)) return prev;
      return item;
    });
    const changed = next.length !== providers.length || next.some(p => {
      const prev = find(p.harness);
      return !prev || p.available !== prev.available || p.binary_source !== prev.binary_source ||
        p.binary_path !== prev.binary_path || p.version !== prev.version || allowed(p) !== allowed(prev) ||
        p.binary_error !== prev.binary_error || p.configured_override !== prev.configured_override ||
        (rescan && JSON.stringify(p.discovered_binaries) !== JSON.stringify(prev.discovered_binaries)) ||
        attempt(p)?.attempt !== attempt(prev)?.attempt || attempt(p)?.state !== attempt(prev)?.state;
    });
    const wasRunning = running();
    providers = next;
    if (!next.some(allowed)) conflict = false;
    if (wasRunning && !running()) {
      pollError = "";
      busyError = false;
    }
    if (changed) {
      stopPoll();
      paintCards();
    }
    render();
    schedule();
    if (notify && changed) onProviders(next);
  }

  async function refresh() {
    if (!visible() || poll || pending) return;
    const request = new AbortController();
    poll = request;
    try {
      const response = await fetch("/api/account/harness-auth/status", {
        cache: "no-store", credentials: "same-origin", signal: request.signal,
      });
      if (request.signal.aborted || !visible()) return;
      if (response.status === 404) {
        legacy = true;
        conflict = false;
        pollError = "";
        paintCards();
        return;
      }
      if (!response.ok) throw new Error();
      const { providers: items } = await response.json();
      if (!Array.isArray(items)) throw new Error();
      if (request.signal.aborted || !visible()) return;
      conflict = false;
      pollError = "";
      sync(items, true);
    } catch {
      if (!request.signal.aborted && (conflict || running())) pollError = t("js.harness_install.status_error");
    } finally {
      if (poll === request) {
        poll = undefined;
        render();
        schedule();
      }
    }
  }

  async function submit(name: string, operation: Operation) {
    const item = find(name);
    if (disposed || !item || !allowed(item) || pending || modal?.name !== name) return;
    const a = attempt(item);
    if (operation === "cancel" ? !active(a) || a?.state === "cancelling" : locked()) return;
    stopPoll();
    pending = operation;
    error = pollError = "";
    busyError = false;
    render();
    const rescan = operation === "rescan";
    const path = rescan ? "/api/account/harness-binary/rescan"
      : "/api/harness/" + encodeURIComponent(name) + "/install" + (operation === "cancel" ? "/cancel" : "");
    let reconcile = false;
    let next: Provider[] | undefined;
    try {
      const response = await fetch(path, {
        method: "POST", credentials: "same-origin", cache: "no-store", signal: lifetime.signal,
        headers: { "Content-Type": "application/json" }, body: "{}",
      });
      const body = response.status === 404 ? null : await response.json().catch(() => null);
      if (disposed || !allowed(find(name))) return;
      if (response.status === 404 && !rescan) {
        legacy = true;
        paintCards();
      } else if (response.status === 409 && !rescan) {
        const code = body?.error?.code;
        conflict = code === "install_in_progress";
        busyError = conflict;
        if (!conflict) error = code === "no_active_install" ? t("js.harness_install.no_active") : t("js.harness_install.harness_busy");
        reconcile = true;
      } else if (!response.ok) {
        throw new Error();
      } else if (rescan) {
        if (!Array.isArray(body?.harness_auth)) throw new Error();
        next = body.harness_auth;
      } else {
        const view: Attempt = body?.data?.install_attempt;
        if (!body?.ok || !view?.attempt || !view.state) throw new Error();
        next = providers.map(p => p.harness === name ? { ...p, install_attempt: view } : p);
      }
    } catch {
      if (disposed) return;
      error = rescan ? t("js.harness_install.rescan_error") : t("js.harness_install.request_error");
      reconcile = !rescan;
    } finally {
      pending = undefined;
      if (!disposed) {
        if (modal?.name !== name) error = "";
        if (next) sync(next, true, rescan);
        else {
          render();
          if (reconcile && allowed(find(name))) void refresh();
          else schedule();
        }
      }
    }
  }

  function actions(container: HTMLElement, item: Provider, title: string, surface: Surface) {
    if (disposed || !item.install) return;
    const slot = el("span", "ws-install-actions");
    container.appendChild(slot);
    paintCard(slot, allowed(item) ? find(item.harness) ?? item : item, title, surface);
    if (!slot.children.length) return slot.remove();
    cards.set(item.harness, { slot: new WeakRef(slot), title, surface });
  }

  function paintCards() {
    for (const [name, card] of cards) {
      const slot = card.slot.deref();
      if (slot) paintCard(slot, find(name), card.title, card.surface);
    }
  }

  // Home may keep this card mounted through the whole attempt. Restore its
  // readiness label even if the final snapshot only changes the install state.
  const readiness = new WeakMap<HTMLElement, { label: string; tone: string }>();
  function homeStatus(slot: HTMLElement, label: string) {
    const chip = slot.closest(".wob-card")?.querySelector<HTMLElement>(".wob-card-head .wob-chip, .wob-card-head .ws-install-chip");
    if (!chip) return;
    const saved = readiness.get(chip);
    if (label) {
      if (!saved) readiness.set(chip, { label: chip.textContent, tone: chip.dataset.tone ?? "muted" });
      chip.className = "ws-install-chip";
      chip.dataset.tone = "active";
      chip.textContent = label;
    } else if (saved) {
      chip.className = "wob-chip";
      chip.dataset.tone = saved.tone;
      chip.textContent = saved.label;
      readiness.delete(chip);
    }
  }

  function paintCard(slot: HTMLElement, item: Provider | undefined, title: string, surface: Surface) {
    slot.replaceChildren();
    const a = item && attempt(item);
    const home = surface === "home";
    const status = active(a) ? (a?.state === "cancelling" ? t("js.harness_install.cancelling") : t("js.harness_install.installing")) : "";
    if (home) homeStatus(slot, status);
    if (!item?.install) return;
    if (item.available && !active(a) && a?.state !== "succeeded") return;
    const info = item.install;
    const name = item.harness;
    if (allowed(item)) {
      const label = active(a) ? t("js.harness_install.progress") : item.available ? t("js.harness_install.result")
        : a ? t("js.harness_install.details") : t("js.harness_install.install");
      const open = button(home ? "wob-btn wob-primary" : "acc-ab solid", label, () => {
        if (disposed || modal || open.disabled || !allowed(find(name))) return;
        const dialog = el("dialog", "ws-install-dialog");
        dialog.setAttribute("aria-labelledby", "ws-install-title");
        dialog.addEventListener("click", event => event.stopPropagation());
        dialog.addEventListener("cancel", event => { event.preventDefault(); close(); });
        dialog.addEventListener("close", () => { if (modal?.dialog === dialog) close(); });
        modal = { dialog, name, title, surface, opener: new WeakRef(open), key: "" };
        error = "";
        busyError = false;
        render();
        document.body.appendChild(dialog);
        dialog.showModal();
      });
      open.dataset.harnessInstall = name;
      if (active(a)) {
        if (!home) {
          const state = el("span", "ws-install-chip", status);
          state.dataset.tone = "active";
          slot.append(state);
        }
      } else if (locked() && !item.available) {
        open.disabled = true;
        open.title = t("js.harness_install.busy");
        open.setAttribute("aria-description", open.title);
      } else if (a && !item.available) {
        const hint = a.state === "cancelled" ? t("js.harness_install.cancelled") : a.state === "failed" ? t("js.harness_install.failed") : t("js.harness_install.not_found");
        slot.append(el("span", "ws-install-hint", hint));
      }
      slot.append(open);
    } else {
      const guide = item.binary_source === "missing_override" ? t("js.harness_install.override") : t("js.harness_install.manual", host(info));
      slot.append(el("span", "ws-install-hint", guide));
    }
    if (!item.available) slot.append(copyButton(t, home ? "wob-btn wob-ghost" : "acc-ab", info, !local));
  }

  function close() {
    if (!modal) return;
    const { dialog, opener, name } = modal;
    modal = undefined;
    if (dialog.open) dialog.close();
    dialog.remove();
    const original = opener.deref();
    const back = original?.isConnected ? original : cards.get(name)?.slot.deref()?.querySelector("button");
    back?.focus({ preventScroll: true });
  }

  function escape(event: KeyboardEvent) {
    if (modal?.dialog.open && event.key === "Escape" && modal.dialog.contains(document.activeElement)) {
      event.preventDefault();
      event.stopImmediatePropagation();
      close();
    }
  }

  function choosePath(name: string) {
    close();
    // Focus the existing picker without changing the selection or toggling
    // an already open custom path editor.
    const fields = document.querySelectorAll<HTMLElement>("[data-binary-custom-input], [data-binary-select]");
    const field = Array.from(fields).find(n => n.dataset.binaryCustomInput === name)
      ?? Array.from(fields).find(n => n.dataset.binarySelect === name);
    field?.focus();
  }

  function render() {
    if (!modal) return;
    const { dialog, title, name, surface } = modal;
    const item = find(name);
    if (!item?.install || (!allowed(item) && !legacy)) return close();
    const info = item.install;
    const a = attempt(item);
    const busy = active(a);
    const override = item.binary_source === "missing_override";
    const detected = !busy && item.available && !override;
    const key = JSON.stringify([a?.attempt, a?.state, a?.reason, pending, error, busyError, pollError,
      locked(), legacy, override, detected, item.binary_path, item.version, info.command, info.host_os, info.shell]);
    if (modal.key === key) {
      const elapsed = dialog.querySelector("time");
      const log = dialog.querySelector(".ws-install-output");
      if (elapsed && a) elapsed.textContent = clock(a.elapsed_ms);
      if (log && a && log.textContent !== a.log_tail) log.textContent = a.log_tail;
      return;
    }
    modal.key = key;
    const head = el("div", "ws-install-head");
    const glyph = el("span", "ws-install-glyph", name === "codex" ? "X" : name.charAt(0).toUpperCase());
    glyph.setAttribute("aria-hidden", "true");
    const heading = el("h2", "", t("js.harness_install.title", title));
    heading.id = "ws-install-title";
    const chip = el("span", "ws-install-chip", busy ? (a?.state === "cancelling" ? t("js.harness_install.cancelling") : t("js.harness_install.installing"))
      : detected ? t("js.harness_install.installed") : t("js.harness_install.missing"));
    chip.dataset.tone = busy ? "active" : detected ? "ok" : "muted";
    const x = button("ws-install-close", "✕", close);
    x.autofocus = true;
    x.title = busy ? t("js.harness_install.background") : t("js.harness_install.close");
    x.setAttribute("aria-label", x.title);
    head.append(glyph, heading, chip, x);
    const body = el("div", "ws-install-body");
    const row = el("div", "ws-install-row");

    function action(label: string, op: Operation, primary = false) {
      const control = button(primary ? "ws-install-btn ws-install-primary" : "ws-install-btn", label, () => {
        if (modal?.dialog === dialog && modal.key === key && !control.disabled) void submit(name, op);
      });
      control.disabled = !!pending || (op === "cancel" ? a?.state === "cancelling" : locked());
      row.append(control);
    }

    function log(view: Attempt) {
      const box = el("pre", "ws-install-log");
      box.tabIndex = 0;
      box.setAttribute("aria-label", t("js.harness_install.log", title));
      box.append(el("span", "ws-install-output", view.log_tail));
      body.append(box);
    }

    if (legacy) {
      body.append(command(info), el("p", "ws-install-hint", t("js.harness_install.unsupported")));
      row.append(copyButton(t, "ws-install-btn", info), button("ws-install-btn", t("js.harness_install.close"), close));
    } else if (a && busy) {
      const line = el("div", "ws-install-run");
      line.setAttribute("role", "status");
      line.append(el("span", "ws-install-spin"), el("b", "", a.state === "cancelling" ? t("js.harness_install.cancelling") : t("js.harness_install.running")),
        el("time", "", clock(a.elapsed_ms)));
      body.append(line);
      log(a);
      action(t("js.harness_install.cancel"), "cancel");
      row.append(button("ws-install-link", t("js.harness_install.background"), close));
    } else if (detected) {
      const success = el("b", "ws-install-success", [title, item.version].filter(Boolean).join(" · "));
      success.setAttribute("role", "status");
      body.append(success);
      if (item.binary_path) body.append(el("code", "ws-install-command", item.binary_path));
      if (a) log(a);
      row.append(button("ws-install-btn ws-install-primary", t("js.harness_install.sign_in"), () => {
        close();
        onSignIn(name);
      }), button("ws-install-btn", t("js.harness_install.close"), close));
    } else {
      if (a || override) {
        const warning = el("div", "ws-install-warning");
        warning.setAttribute("role", "alert");
        if (a?.state === "failed") {
          warning.classList.add("ws-install-fail");
          warning.append(el("b", "", t("js.harness_install.failed")), el("span", "", failure(t, a.reason)));
        } else if (a?.state === "cancelled") {
          warning.append(el("b", "", t("js.harness_install.cancelled")), el("span", "", t("js.harness_install.partial")));
        } else {
          warning.append(el("b", "", t("js.harness_install.not_found")));
          if (!override) warning.append(el("span", "", t("js.harness_install.undetected")));
        }
        if (override) warning.append(el("span", "", t("js.harness_install.override")));
        body.append(warning);
        if (a) log(a);
      }
      body.append(command(info));
      if (!a) body.append(el("p", "ws-install-hint", t("js.harness_install.confirm")));
      action(a ? t("js.harness_install.retry") : t("js.harness_install.start"), "install", true);
      row.append(copyButton(t, "ws-install-btn", info));
      if (a || override) {
        action(pending === "rescan" ? t("js.harness_install.rescanning") : t("js.harness_install.rescan"), "rescan");
        if (surface === "settings") {
          row.append(button("ws-install-link", t("js.harness_install.path"), () => choosePath(name)));
        } else {
          const settings = el("a", "ws-install-link", t("js.harness_install.settings"));
          settings.href = "/settings?section=account";
          settings.addEventListener("click", event => {
            const shell = window as Window & { wsOpenSettings?: (path: string) => void };
            if (shell.wsOpenSettings) {
              event.preventDefault();
              close();
              shell.wsOpenSettings("/settings?section=account");
            }
          });
          row.append(settings);
        }
      }
      row.append(button("ws-install-btn", a ? t("js.harness_install.close") : t("js.harness_install.cancel"), close));
    }
    const message = pollError || error || (!busy && !detected && (busyError || running()) ? t("js.harness_install.busy") : "");
    if (message) {
      const alert = el("div", "ws-install-warning", message);
      alert.setAttribute("role", "alert");
      body.append(alert);
    }
    body.append(row);
    dialog.replaceChildren(head, body);
    if (dialog.open) x.focus({ preventScroll: true });
  }

  function destroy() {
    disposed = true;
    stopPoll();
    lifetime.abort();
    document.removeEventListener("visibilitychange", visibility);
    window.removeEventListener("keydown", escape, true);
    close();
    for (const { slot } of cards.values()) slot.deref()?.remove();
    cards.clear();
    providers = [];
  }

  document.addEventListener("visibilitychange", visibility);
  window.addEventListener("keydown", escape, true);
  return { sync: (items: Provider[]) => sync(items), actions, visibility, destroy };
}
