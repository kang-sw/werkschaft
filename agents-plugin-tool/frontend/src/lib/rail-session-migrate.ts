// The session rail's Move/Clone dialog. A <dialog> made once outside the
// streamed rail (every rail swap replaces #rlist), opened by a drop on
// another workspace or worktree or by the row menu's Move to…/Clone to….
// It reads the daemon's preview for the source session, lets the user pick
// the mode and the target workspace/worktree, gates submit on the preview's
// readiness for the mode, and runs the migration. Every request bumps seq;
// an answer to an earlier request, or to a closed dialog, is dropped.

import {
  EXECUTE_ROUTE,
  PREVIEW_ROUTE,
  applyRefusal,
  blockersFor,
  findTarget,
  isCurrentSelection,
  migrationDropTarget,
  migrationEligible,
  migrationGate,
  migrationReasonKey,
  parsePreview,
  parseRefusal,
  parseResult,
  readyFor,
  reselectWorkspace,
  selectTarget,
  targetDisabledReason,
  targetFailureReason,
  targetRoot,
  worktreeLabel,
  worktreeSelectable,
} from "./rail-session-migrate-model.ts";
import type {
  MigrationDropTarget,
  MigrationGate,
  MigrationMode,
  MigrationOverFacts,
  MigrationPreview,
  MigrationSelection,
  MigrationSourceFacts,
  MigrationTarget,
} from "./rail-session-migrate-model.ts";
import { collectRailSnapshot, createMigrationLiveController } from "./rail-session-migrate-state.ts";
import type { MigrationRailSnapshot, RailUpdate } from "./rail-session-migrate-state.ts";

export type TranslateFn = (key: string, ...args: Array<string | number>) => string;

export interface FetchReply {
  status: number;
  text(): Promise<string>;
}

export type FetchLike = (input: string, init: RequestInit) => Promise<FetchReply>;

export interface MigrateOpenDetail {
  rid: string;
  label?: string;
  mode?: MigrationMode;
  // The drop target to preselect; the menu leaves them empty.
  workspace?: string;
  worktree?: string;
  // Opens the created session (the page's own navigation).
  onOpenSession?: (url: string) => void;
  onClose?: () => void;
  toast?: (text: string) => void;
}

export interface HoldConfirmOptions {
  duration?: number;
  mode?: "bar" | "radial";
  canStart?: (el: HTMLElement) => boolean;
  onConfirm?: (el: HTMLElement, held: boolean) => void;
}

export interface HoldConfirmHandle {
  sync(): void;
  destroy(): void;
}

export interface HoldConfirmApi {
  attach(el: HTMLElement, opts?: HoldConfirmOptions): HoldConfirmHandle;
}

export interface MigrateDialogOptions {
  doc: Document;
  fetch?: FetchLike;
  t?: TranslateFn;
  hold?: HoldConfirmApi | null;
}

export interface MigrateSnapshot {
  open: boolean;
  seq: number;
  rid: string;
  mode: MigrationMode;
  preview: MigrationPreview | null;
  selection: MigrationSelection;
  root: string;
  busy: boolean;
  checking: boolean;
  error: string;
  gate: MigrationGate;
}

export interface MigrateDialog {
  open(detail: MigrateOpenDetail): void;
  close(): void;
  destroy(): void;
  snapshot(): MigrateSnapshot;
  readonly element: HTMLDialogElement | null;
}

export interface RailMigrateApi {
  eligible(src: MigrationSourceFacts | null | undefined): boolean;
  dropTarget(
    src: MigrationSourceFacts | null | undefined,
    over: MigrationOverFacts | null | undefined,
  ): MigrationDropTarget | null;
  open(detail: MigrateOpenDetail): void;
  close(): void;
  // Live migration notices: the rail stream hands full/keyed rail updates to
  // this controller, which notifies terminal transitions and keeps a framed
  // migration-state placeholder page current without polling.
  railUpdate?(update: RailUpdate): void;
}

type WinWithMigrate = Window & {
  WsRailMigrate?: RailMigrateApi;
  WsHoldConfirm?: HoldConfirmApi;
  WsToast?: { show(content: string, opts?: { kind?: string }): unknown };
  wsT?: TranslateFn;
  __wsMigUpdates?: RailUpdate[];
};

function fill(key: string, args: Array<string | number>): string {
  return args.reduce<string>((acc, arg, i) => acc.replace(`{${i}}`, String(arg)), key);
}

function translator(doc: Document): TranslateFn {
  return (key, ...args) => {
    const win = doc.defaultView as WinWithMigrate | null;
    return win && typeof win.wsT === "function" ? win.wsT(key, ...args) : fill(key, args);
  };
}

function defaultFetch(doc: Document): FetchLike {
  return (input, init) => {
    const win = doc.defaultView;
    const f = win && typeof win.fetch === "function" ? win.fetch.bind(win) : globalThis.fetch;
    return f(input, init);
  };
}

interface PostReply {
  status: number;
  json: unknown;
  text: string;
}

export function createMigrateDialog(opts: MigrateDialogOptions): MigrateDialog {
  const doc = opts.doc;
  const t = opts.t ?? translator(doc);
  const fetchFn = opts.fetch ?? defaultFetch(doc);

  const S = {
    seq: 0,
    open: false,
    detail: null as MigrateOpenDetail | null,
    rid: "",
    label: "",
    mode: "move" as MigrationMode,
    want: { workspace: "", worktree: "" } as MigrationSelection,
    preview: null as MigrationPreview | null,
    sel: { workspace: "", worktree: "" } as MigrationSelection,
    checking: false,
    failed: false,
    busy: false,
    error: "",
  };

  let dl: HTMLDialogElement | null = null;
  let where: HTMLElement;
  let moveBtn: HTMLButtonElement;
  let cloneBtn: HTMLButtonElement;
  let wsRow: HTMLElement;
  let wsSel: HTMLSelectElement;
  let wtRow: HTMLElement;
  let wtSel: HTMLSelectElement;
  let note: HTMLElement;
  let facts: HTMLElement;
  let msg: HTMLElement;
  let recheck: HTMLButtonElement;
  let moveGo: HTMLButtonElement;
  let cloneGo: HTMLButtonElement;
  let wsBuilt: MigrationTarget[] | null = null;
  let wtBuiltFor: MigrationTarget | null = null;
  let previewAC: AbortController | null = null;
  let holdCtrl: HoldConfirmHandle | null = null;

  function resolveHoldApi(): HoldConfirmApi | null {
    if (opts.hold !== undefined) return opts.hold;
    const win = doc.defaultView as WinWithMigrate | null;
    const api = win && win.WsHoldConfirm;
    return api && typeof api.attach === "function" ? api : null;
  }

  function ensureHold(): void {
    if (holdCtrl) return;
    const api = resolveHoldApi();
    if (!api) return;
    holdCtrl = api.attach(moveGo, {
      duration: 1500,
      mode: "bar",
      canStart: (el) =>
        !moveGo.disabled &&
        el.getAttribute("aria-disabled") !== "true" &&
        S.open &&
        S.mode === "move" &&
        !S.busy &&
        !S.checking &&
        gateNow().ok,
      onConfirm: (_el, held) => {
        if (S.mode !== "move" || !held) return;
        void submit(true);
      },
    });
  }

  function destroyHold(): void {
    if (!holdCtrl) return;
    holdCtrl.destroy();
    holdCtrl = null;
    moveGo.classList.remove("d-hold-btn");
    moveGo.removeAttribute("data-hold-mode");
  }

  function syncHold(): void {
    if (S.open && S.mode === "move") ensureHold();
    else destroyHold();
  }

  function abortPreview(): void {
    if (previewAC) {
      previewAC.abort();
      previewAC = null;
    }
  }

  function mk<K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text?: string): HTMLElementTagNameMap[K] {
    const n = doc.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined) n.textContent = text;
    return n;
  }

  function button(cls: string, text: string): HTMLButtonElement {
    const b = mk("button", cls, text);
    b.type = "button";
    return b;
  }

  function build(): HTMLDialogElement {
    const d = mk("dialog", "rdeldlg rmigdlg");
    const hd = d.appendChild(mk("h2", "rdhd"));
    hd.id = "rmig-hd";
    d.setAttribute("aria-labelledby", hd.id);
    hd.appendChild(mk("span", "", t("js.rail.mig.title")));
    where = d.appendChild(mk("code", "rdpath"));

    const seg = d.appendChild(mk("div", "rmig-seg"));
    seg.setAttribute("role", "group");
    seg.setAttribute("aria-label", t("js.rail.mig.mode"));
    moveBtn = seg.appendChild(button("rmig-opt", t("js.rail.mig.mode.move")));
    cloneBtn = seg.appendChild(button("rmig-opt", t("js.rail.mig.mode.clone")));
    moveBtn.addEventListener("click", () => setMode("move"));
    cloneBtn.addEventListener("click", () => setMode("clone"));

    wsRow = d.appendChild(mk("label", "rmig-field"));
    wsRow.appendChild(mk("span", "rmig-lbl", t("js.rail.mig.field.workspace")));
    wsSel = wsRow.appendChild(mk("select", "rmig-sel"));
    wsSel.addEventListener("change", () => {
      if (!S.preview || S.busy) return;
      S.sel = reselectWorkspace(S.preview.targets, wsSel.value, S.mode, S.preview.currentClone);
      // Preserve any explicit stale drop expectation until a deliberate workspace choice.
      if (S.sel.workspace) S.want = { ...S.sel };
      S.error = "";
      render();
    });
    wtRow = d.appendChild(mk("label", "rmig-field"));
    wtRow.appendChild(mk("span", "rmig-lbl", t("js.rail.mig.field.worktree")));
    wtSel = wtRow.appendChild(mk("select", "rmig-sel"));
    wtSel.addEventListener("change", () => {
      if (!S.preview || S.busy) return;
      S.sel = { workspace: S.sel.workspace, worktree: wtSel.value };
      // Preserve any explicit stale drop expectation until a deliberate valid worktree choice.
      if (targetRoot(S.preview.targets, S.sel, S.mode, S.preview.currentClone)) S.want = { ...S.sel };
      S.error = "";
      render();
    });

    note = d.appendChild(mk("p", "rdnote"));
    facts = d.appendChild(mk("div", "rdfacts"));
    facts.setAttribute("aria-live", "polite");
    msg = d.appendChild(mk("p", "rdmsg err"));
    msg.setAttribute("role", "alert");

    const row = d.appendChild(mk("div", "rdrow"));
    recheck = row.appendChild(button("pbtn rmig-recheck", t("js.rail.mig.recheck")));
    const cancel = row.appendChild(button("pbtn", t("js.rail.cancel")));
    moveGo = row.appendChild(button("pbtn danger", t("js.rail.mig.mode.move")));
    cloneGo = row.appendChild(button("pbtn go", t("js.rail.mig.mode.clone")));
    recheck.addEventListener("click", () => {
      if (S.busy || S.checking) return;
      preview();
    });
    cancel.addEventListener("click", () => close());
    cloneGo.addEventListener("click", () => {
      if (S.mode !== "clone") return;
      void submit(false);
    });
    d.addEventListener("cancel", (e) => {
      e.preventDefault();
      close();
    });
    // The close event is queued: by the time it lands, a later open may
    // show the dialog again, which this instance must not end.
    d.addEventListener("close", () => {
      if (S.open && !d.open) finish();
    });
    return d;
  }

  // finish ends the open instance: answers still in flight belong to it.
  function finish(): void {
    S.seq++;
    S.open = false;
    S.busy = false;
    S.checking = false;
    S.error = "";
    abortPreview();
    destroyHold();
    const detail = S.detail;
    S.detail = null;
    if (detail && detail.onClose) detail.onClose();
  }

  function setMode(m: MigrationMode): void {
    if (S.busy || S.mode === m) return;
    S.mode = m;
    wsBuilt = null;
    wtBuiltFor = null;
    syncHold();
    if (!S.failed) S.error = "";
    render();
  }

  function placeholderOption(): HTMLOptionElement {
    const o = mk("option", "", "—");
    o.value = "";
    o.disabled = true;
    return o;
  }

  function rebuildTargets(): void {
    const targets = S.preview ? S.preview.targets : [];
    if (wsBuilt === targets) return;
    wsBuilt = targets;
    const currentClone = !!(S.preview && S.preview.currentClone);
    wsSel.textContent = "";
    if (targets.length) wsSel.appendChild(placeholderOption());
    for (const tg of targets) {
      const o = mk("option", "");
      o.value = tg.workspace;
      const disabled = targetDisabledReason(tg, S.mode, currentClone);
      o.textContent = disabled ? tg.name + " — " + t(migrationReasonKey(disabled)) : tg.name;
      o.title = tg.workspace;
      o.disabled = !!disabled;
      wsSel.appendChild(o);
    }
    wtBuiltFor = null;
  }

  function rebuildWorktrees(tg: MigrationTarget | null): void {
    if (wtBuiltFor === tg) return;
    wtBuiltFor = tg;
    wtSel.textContent = "";
    if (!tg) return;
    const currentClone = !!(S.preview && S.preview.currentClone);
    if (tg.worktrees.length) wtSel.appendChild(placeholderOption());
    for (const w of tg.worktrees) {
      const o = mk("option", "");
      o.value = w.path;
      let text = worktreeLabel(w);
      if (w.primary) text += " · " + t("js.rail.mig.wt.primary");
      if (w.current) text += " · " + t("js.rail.mig.wt.current");
      o.textContent = text;
      o.title = w.path;
      o.disabled = !worktreeSelectable(tg, w.path, S.mode, currentClone);
      wtSel.appendChild(o);
    }
  }

  function fact(text: string, tone: string): HTMLElement {
    const f = facts.appendChild(mk("div", "rdfact" + (tone ? " " + tone : "")));
    f.appendChild(mk("span", "", text));
    return f;
  }

  function drawFacts(gate: MigrationGate): void {
    facts.textContent = "";
    const p = S.preview;
    if (S.checking) {
      fact(t("js.rail.mig.checking"), "");
      return;
    }
    if (!p) return;
    if (!p.eligible) {
      fact(t(migrationReasonKey(p.ineligible || "unknown")), "bad");
      return;
    }
    const blockers = blockersFor(p, S.mode);
    if (!readyFor(p, S.mode)) {
      fact(t(S.mode === "move" ? "js.rail.mig.blocked.move" : "js.rail.mig.blocked.clone"), "bad");
      if (!blockers.length) fact(t("js.rail.mig.blocked"), "bad");
      for (const b of blockers) {
        const f = fact(t(migrationReasonKey(b.kind)) + (b.count > 1 ? " (" + b.count + ")" : ""), "bad");
        f.setAttribute("data-kind", b.kind);
        if (b.items.length) {
          const ul = facts.appendChild(mk("ul", "rdpaths"));
          for (const it of b.items) {
            const li = ul.appendChild(mk("li", "", it));
            li.title = it;
          }
        }
      }
      const targetReason = targetFailureReason(p.targets, S.sel, S.mode, p.currentClone);
      if (targetReason) {
        fact(t(p.targets.length ? migrationReasonKey(targetReason) : "js.rail.mig.none"), "warn");
      }
      return;
    }
    if (!gate.ok && gate.reason !== "busy") {
      fact(t(p.targets.length ? migrationReasonKey(gate.reason) : "js.rail.mig.none"), "warn");
      return;
    }
    fact(t(S.mode === "move" ? "js.rail.mig.ready.move" : "js.rail.mig.ready.clone"), "ok");
  }

  function gateNow(): MigrationGate {
    return migrationGate(S.preview, S.mode, S.sel, S.busy, S.failed);
  }

  function render(): void {
    if (!dl) return;
    const p = S.preview;
    const name = S.label || (p && p.label) || S.rid;
    const root = p ? p.root : "";
    where.textContent = root ? name + " · " + root : name;
    where.title = root || name;

    moveBtn.setAttribute("aria-pressed", String(S.mode === "move"));
    cloneBtn.setAttribute("aria-pressed", String(S.mode === "clone"));
    moveBtn.classList.toggle("on", S.mode === "move");
    cloneBtn.classList.toggle("on", S.mode === "clone");
    moveBtn.disabled = cloneBtn.disabled = S.busy;

    rebuildTargets();
    const tg = p ? findTarget(p.targets, S.sel.workspace) : null;
    wsRow.hidden = !p || !p.targets.length;
    wsSel.value = S.sel.workspace;
    wsSel.disabled = S.busy;
    // A plain folder (or a repository listing no worktree) has no choice
    // to offer: the target is the workspace root.
    const showWt = !!tg && tg.repo && tg.worktrees.length > 0;
    rebuildWorktrees(showWt ? tg : null);
    wtRow.hidden = !showWt;
    wtSel.value = showWt ? S.sel.worktree : "";
    wtSel.disabled = S.busy;

    const wsInvalid = !!p && p.targets.length > 0 && !S.sel.workspace;
    if (wsInvalid) wsSel.setAttribute("aria-invalid", "true");
    else wsSel.removeAttribute("aria-invalid");
    const wtInvalid = showWt && !S.sel.worktree;
    if (wtInvalid) wtSel.setAttribute("aria-invalid", "true");
    else wtSel.removeAttribute("aria-invalid");

    const inPlace = !!p && S.mode === "clone" && p.currentClone && isCurrentSelection(p.targets, S.sel);
    note.textContent = t(S.mode === "move" ? "js.rail.mig.move.warn" : inPlace ? "js.rail.mig.in_place" : "js.rail.mig.clone.note");
    note.className = "rdnote" + (S.mode === "move" ? " warn" : " rmig-info");

    const gate = gateNow();
    drawFacts(gate);
    msg.textContent = S.error;
    msg.hidden = !S.error;

    const isMove = S.mode === "move";
    const holdMissing = isMove && !holdCtrl;
    moveGo.hidden = !isMove;
    moveGo.disabled = !isMove || !gate.ok || holdMissing;
    moveGo.setAttribute("aria-busy", String(isMove && S.busy));
    cloneGo.hidden = isMove;
    cloneGo.disabled = isMove || !gate.ok;
    cloneGo.setAttribute("aria-busy", String(!isMove && S.busy));
    if (holdCtrl) holdCtrl.sync();
    recheck.disabled = S.busy || S.checking;
    dl.setAttribute("data-mode", S.mode);
  }

  async function post(route: string, body: unknown, signal?: AbortSignal): Promise<PostReply> {
    try {
      const init: RequestInit = {
        method: "POST",
        credentials: "same-origin",
        cache: "no-store",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      };
      if (signal) init.signal = signal;
      const r = await fetchFn(route, init);
      const text = await r.text();
      let json: unknown = null;
      try {
        json = text ? JSON.parse(text) : null;
      } catch {
        json = null;
      }
      return { status: r.status, json, text };
    } catch {
      return { status: 0, json: null, text: "" };
    }
  }

  function errText(r: PostReply): string {
    if (r.status === 0) return t("js.post.unreachable");
    const text = r.text.trim();
    return text || "HTTP " + r.status;
  }

  function preview(): Promise<void> {
    const n = ++S.seq;
    abortPreview();
    const ac = typeof AbortController === "function" ? new AbortController() : null;
    previewAC = ac;
    S.checking = true;
    S.failed = false;
    S.preview = null;
    S.error = "";
    render();
    return post(PREVIEW_ROUTE, { reply_id: S.rid }, ac?.signal).then((r) => {
      if (previewAC === ac) previewAC = null;
      if (n !== S.seq) return;
      S.checking = false;
      const p = r.status === 200 ? parsePreview(r.json) : null;
      if (p) {
        S.preview = p;
        S.sel = S.want.workspace || S.want.worktree
          ? selectTarget(p.targets, S.want, S.mode, p.currentClone)
          : targetRoot(p.targets, S.sel, S.mode, p.currentClone)
            ? S.sel
            : selectTarget(p.targets, {}, S.mode, p.currentClone);
      } else {
        S.failed = true;
        S.error = r.status === 200 ? t("js.rail.mig.blocked") : errText(r);
      }
      render();
    });
  }

  function submit(fromHold = false): Promise<void> | undefined {
    const gate = gateNow();
    if (!gate.ok || !S.preview) return undefined;
    if (S.mode === "move" && (!holdCtrl || !fromHold)) return undefined;
    if (S.mode === "move" && S.preview.currentClone && isCurrentSelection(S.preview.targets, S.sel)) return undefined;
    const root = targetRoot(S.preview.targets, S.sel, S.mode, S.preview.currentClone);
    if (!root) return undefined;
    const mode = S.mode;
    const detail = S.detail;
    const n = ++S.seq;
    S.busy = true;
    S.error = "";
    render();
    return post(EXECUTE_ROUTE, { reply_id: S.rid, mode, target_root: root }).then((r) => {
      const res = r.status === 200 ? parseResult(r.json) : null;
      if (n !== S.seq) {
        // The dialog closed meanwhile; the daemon still did it.
        if (res && detail && detail.toast) {
          if (res.preparing) detail.toast(t("js.rail.mig.preparing"));
          else detail.toast(t(mode === "move" ? "js.rail.mig.done.move" : "js.rail.mig.done.clone"));
        }
        return;
      }
      S.busy = false;
      if (res) {
        if (res.preparing) {
          close();
          if (detail && detail.toast) detail.toast(t("js.rail.mig.preparing"));
          return;
        }
        close();
        if (detail && detail.onOpenSession) detail.onOpenSession(res.url);
        return;
      }
      if (r.status === 200) {
        // An unparseable 200 may have already completed on the daemon; keep
        // submit disabled until the user re-checks or closes.
        S.failed = true;
        S.preview = null;
        S.error = t("js.rail.mig.blocked");
      } else if (r.status === 409) {
        const refusal = parseRefusal(r.json);
        if (refusal && S.preview) S.preview = applyRefusal(S.preview, mode, refusal);
        S.error = (refusal && refusal.error) || errText(r);
      } else {
        S.error = errText(r);
      }
      render();
    });
  }

  function open(detail: MigrateOpenDetail): void {
    if (!detail || !detail.rid) return;
    if (!dl) dl = build();
    if (S.open) finish();
    S.detail = detail;
    S.rid = detail.rid;
    S.label = detail.label || "";
    S.mode = detail.mode === "clone" ? "clone" : "move";
    S.want = { workspace: detail.workspace || "", worktree: detail.worktree || "" };
    S.sel = { ...S.want };
    S.busy = false;
    S.open = true;
    wsBuilt = null;
    syncHold();
    if (!dl.parentNode) doc.body.appendChild(dl);
    void preview();
    if (!dl.open) dl.showModal();
    (S.mode === "move" ? moveBtn : cloneBtn).focus();
  }

  function close(): void {
    if (S.open) finish();
    if (dl && dl.open) dl.close();
  }

  function destroy(): void {
    close();
    destroyHold();
    if (dl) {
      dl.remove();
      dl = null;
    }
    wsBuilt = null;
    wtBuiltFor = null;
  }

  return {
    open,
    close,
    destroy,
    snapshot(): MigrateSnapshot {
      const p = S.preview;
      return {
        open: S.open,
        seq: S.seq,
        rid: S.rid,
        mode: S.mode,
        preview: p,
        selection: { ...S.sel },
        root: p ? targetRoot(p.targets, S.sel, S.mode, p.currentClone) : "",
        busy: S.busy,
        checking: S.checking,
        error: S.error,
        gate: gateNow(),
      };
    },
    get element() {
      return dl;
    },
  };
}

// mount installs window.WsRailMigrate: the classic rail reads the drag's
// cross target and the menu's eligibility from it and opens the dialog.
// Without it (no module) the rail keeps refusing cross-group drops.
export function mount(doc: Document, opts: Omit<MigrateDialogOptions, "doc"> = {}): RailMigrateApi | null {
  const win = doc.defaultView as WinWithMigrate | null;
  if (!win) return null;
  if (win.WsRailMigrate) return win.WsRailMigrate;
  let dialog: MigrateDialog | null = null;
  const live = createMigrationLiveController({
    doc,
    t: translator(doc),
    toast(text, toastOpts) {
      const w = doc.defaultView as WinWithMigrate | null;
      if (w && w.WsToast && typeof w.WsToast.show === "function") w.WsToast.show(text, toastOpts);
    },
  });
  const api: RailMigrateApi = {
    eligible: migrationEligible,
    dropTarget: migrationDropTarget,
    open(detail) {
      dialog = dialog || createMigrateDialog({ doc, ...opts });
      dialog.open(detail);
    },
    close() {
      if (dialog) dialog.close();
    },
    railUpdate(update) {
      live.railUpdate(update);
    },
  };
  win.WsRailMigrate = api;
  const queued = win.__wsMigUpdates;
  if (Array.isArray(queued)) {
    win.__wsMigUpdates = [];
    for (const update of queued) live.railUpdate(update);
  } else if (!live.isPlaceholder()) {
    const root = typeof doc.getElementById === "function" ? doc.getElementById("rail") : null;
    if (root && typeof root.querySelectorAll === "function") {
      live.prime(collectRailSnapshot(root) as MigrationRailSnapshot);
    }
  }
  return api;
}
