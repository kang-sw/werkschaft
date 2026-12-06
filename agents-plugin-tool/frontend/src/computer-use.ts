export interface ComputerUseState {
  id?: string;
  lead?: boolean;
  is_child?: boolean;
  parent_id?: string;
  parent?: unknown;
  permission_level?: string;
  computer_use_access?: boolean;
}

type Translate = (key: string, ...args: unknown[]) => string;
export function computerUseLead(state: ComputerUseState | null | undefined): boolean {
  return !!(state?.id && state.lead && !state.is_child && !state.parent_id && !state.parent);
}

export function createComputerUseCommand(options: {
  target: () => ComputerUseState | null;
  enable: (id: string) => Promise<unknown>;
  current: () => boolean;
  commit: (text: string) => void;
  warn: (message: string) => void;
  tr: Translate;
}) {
  let pending = false;
  return async (text: string): Promise<void> => {
    if (pending) return;
    const state = options.target();
    if (!computerUseLead(state)) {
      options.warn(options.tr("js.computer_use.lead_only"));
      return;
    }
    pending = true;
    try {
      await options.enable(state!.id!);
      if (options.current()) options.commit(text.trim());
    } catch (error) {
      options.warn(options.tr("js.computer_use.failed") +
        (error instanceof Error && error.message ? ": " + error.message : ""));
    } finally {
      pending = false;
    }
  };
}

export function mountComputerUseToggle(options: {
  host: HTMLElement;
  state: () => ComputerUseState | null;
  busy: () => boolean;
  post: (enabled: boolean) => void;
  tr: Translate;
}) {
  const { host, tr } = options, doc = host.ownerDocument;
  const section = doc.createElement("div");
  section.className = "lmenu-tog-blk";
  section.dataset.computerUseSection = "1";
  const row = doc.createElement("div");
  row.className = "lmenu-tog-row";
  const label = doc.createElement("span");
  label.className = "lmenu-tog-title";
  label.textContent = tr("js.computer_use.title");
  label.title = tr("js.computer_use.hint");
  const toggle = doc.createElement("button");
  toggle.type = "button";
  toggle.className = "lmenu-sw";
  toggle.dataset.computerUseToggle = "1";
  toggle.setAttribute("role", "switch");
  toggle.setAttribute("aria-label", label.textContent);
  toggle.title = label.title;
  const value = doc.createElement("span");
  value.className = "lmenu-sw-state";
  toggle.append(value, doc.createElement("i"));
  const note = doc.createElement("p");
  note.className = "lmenu-extchat-eff";
  note.dataset.computerUseUnavailable = "1";
  note.setAttribute("role", "status");
  note.textContent = tr("js.computer_use.read_only");
  row.append(label, toggle);
  section.append(row, note);
  host.append(section);
  toggle.addEventListener("click", () => {
    const state = options.state();
    if (!options.busy() && computerUseLead(state)) options.post(!state?.computer_use_access);
  });
  function sync() {
    const state = options.state();
    section.hidden = !computerUseLead(state);
    const enabled = !!state?.computer_use_access;
    toggle.setAttribute("aria-checked", String(enabled));
    toggle.disabled = options.busy() || section.hidden;
    value.textContent = tr(enabled ? "js.dc.on" : "js.dc.off");
    note.hidden = state?.permission_level !== "read-only";
  }
  sync();
  return { sync };
}

export interface ComputerUseStatus {
  version?: string;
  path?: string;
  available?: boolean;
  error?: string;
}

export async function requestComputerUse(
  install: boolean, request: typeof fetch = fetch,
): Promise<ComputerUseStatus> {
  const response = await request(install ? "/api/computer-use/install" : "/api/computer-use", {
    method: install ? "POST" : "GET", credentials: "same-origin", cache: "no-store",
  });
  let result: ComputerUseStatus = {};
  try { result = await response.json() as ComputerUseStatus; } catch { /* Plain older-daemon 404. */ }
  if (!response.ok) throw new Error(typeof result.error === "string" ? result.error : String(response.status));
  return result;
}

export function mountComputerUseSettings(options: {
  host: HTMLElement;
  override: () => string;
  tr: Translate;
  request?: (install: boolean) => Promise<ComputerUseStatus>;
}) {
  const { host, tr } = options, doc = host.ownerDocument;
  const box = doc.createElement("div");
  box.dataset.computerUseStatus = "1";
  const status = doc.createElement("p"), version = doc.createElement("p");
  const path = doc.createElement("code"), error = doc.createElement("p");
  status.className = version.className = error.className = "hint";
  status.setAttribute("role", "status");
  error.setAttribute("role", "alert");
  const install = doc.createElement("button"), refresh = doc.createElement("button");
  install.type = refresh.type = "button";
  install.className = "btn pri";
  refresh.className = "btn";
  refresh.textContent = tr("js.computer_use.refresh");
  box.append(status, version, path, error, install, refresh);
  host.append(box);
  let busy = false, result: ComputerUseStatus = {};
  function sync() {
    const override = options.override().trim();
    const matches = !override || result.path === override;
    status.textContent = tr(matches && result.available ? "js.computer_use.available" : "js.computer_use.missing") +
      (override ? " · " + tr("js.computer_use.override") : "");
    version.textContent = matches && result.version ? tr("js.computer_use.version", result.version) : "";
    version.hidden = !version.textContent;
    path.textContent = override || result.path || "";
    path.hidden = !path.textContent;
    error.textContent = result.error || "";
    error.hidden = !error.textContent;
    install.textContent = tr(busy ? "js.computer_use.installing" : "js.computer_use.install");
    install.disabled = busy || !!override;
    refresh.disabled = busy;
  }
  async function load(doInstall: boolean) {
    if (busy || doInstall && options.override().trim()) return;
    busy = true; sync();
    try { result = await (options.request || requestComputerUse)(doInstall); }
    catch (cause) {
      result = { ...result, error: tr("js.computer_use.failed") +
        (cause instanceof Error ? ": " + cause.message : "") };
    } finally { busy = false; sync(); }
  }
  install.addEventListener("click", () => { void load(true); });
  refresh.addEventListener("click", () => { void load(false); });
  const ready = load(false);
  return { ready, refresh: () => load(false) };
}
