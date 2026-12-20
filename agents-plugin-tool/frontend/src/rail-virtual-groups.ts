import {
  VIRTUAL_GROUP_NAME_MAX,
  VIRTUAL_HOLD_MS,
  VIRTUAL_VIEW_STORAGE_KEY,
  parseVirtualViewMode,
  serializeVirtualViewMode,
  trimGroupName,
  validateGroupName,
  type VirtualRefusal,
} from "./lib/rail-virtual-groups-model.ts";

interface VirtualReply {
  applied?: boolean;
  reason?: string;
  gen?: number;
}

interface HoldDelegate {
  cancel(): void;
  destroy(): void;
}

interface HoldConfirmApi {
  delegate(
    container: Element,
    selector: string,
    opts: {
      duration?: number | ((el: Element) => number);
      mode?: string;
      onConfirm?: (el: Element, done: boolean) => void;
      onCancel?: (el: Element, reason?: string) => void;
    },
  ): HoldDelegate;
  cancelAll?(): void;
  isHolding?(): boolean;
}

interface RailVirtualMenuEntry {
  label: string;
  disabled?: boolean;
  reason?: string;
  checked?: boolean;
  run?: () => void;
}

interface ToastApi {
  show(content: string, opts?: { kind?: string; duration?: number }): unknown;
}

declare global {
  interface Window {
    wsTn?: (key: string, n: number, ...args: unknown[]) => string;
    WsToast?: ToastApi;
    WsHoldConfirm?: HoldConfirmApi;
    wsRailRelease?: () => void;
    WsRailVirtual?: {
      reapply(): void;
      busy(): boolean;
      toggle(on?: boolean): void;
      viewOn(): boolean;
      menuItems(row: Element): RailVirtualMenuEntry[];
      assignDrop(rid: string, gid: string, ref: string, after: boolean): void;
    };
  }
}

function t(key: string, fallback?: string): string {
  const fn = window.wsT;
  if (typeof fn === "function") {
    const value = fn(key);
    if (typeof value === "string" && value && value !== key) return value;
  }
  return fallback ?? key;
}

function toast(message: string, kind = "info"): void {
  if (!message) return;
  window.WsToast?.show(message, { kind });
}

const refusalKeys: Readonly<Record<string, string>> = {
  unknown: "js.rail.virtual.unknown",
  ended: "js.rail.virtual.ended",
  child: "js.rail.virtual.child",
  unadmitted: "js.rail.virtual.unadmitted",
  group: "js.rail.virtual.group",
  name: "js.rail.virtual.name",
  duplicate: "js.rail.virtual.duplicate",
  confirm: "js.rail.virtual.confirm",
  invalid: "js.rail.virtual.invalid",
  retry: "js.rail.virtual.retry",
  store: "js.rail.virtual.store",
  self: "js.rail.virtual.self",
  not_applied: "js.rail.virtual.not_applied",
  unchanged: "js.rail.virtual.unchanged",
};

function refusalText(reason: string | undefined, status?: number): string {
  if (reason) {
    const key = refusalKeys[reason];
    if (key) {
      const text = t(key, "");
      if (text && text !== key) return text;
    }
  }
  return status === 0 ? t("js.rail.virtual.unreachable") : t("js.rail.virtual.refused");
}

function postOp(body: Record<string, unknown>): Promise<{ status: number; reply: VirtualReply }> {
  return fetch("/rail/virtual-groups", {
    method: "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  })
    .then(async (res) => {
      let reply: VirtualReply = {};
      try {
        reply = (await res.json()) as VirtualReply;
      } catch {
        reply = {};
      }
      return { status: res.status, reply };
    })
    .catch(() => ({ status: 0, reply: {} as VirtualReply }));
}

let viewOn = false;
let posting = 0;
let holdDelegate: HoldDelegate | null = null;
let drag: VirtualDrag | null = null;
let dragClickSuppress = false;
let initialized = false;
let pendingSync = false;
const vrowSignatures = new WeakMap<HTMLElement, string>();

function releaseRail(): void {
  try {
    window.wsRailRelease?.();
  } catch {
    /* the classic rail script may not be loaded on a minimal page */
  }
}

function postBusy(
  body: Record<string, unknown>,
  done: (result: { status: number; reply: VirtualReply }) => void,
): void {
  posting++;
  postOp(body).then((result) => {
    done(result);
    posting = Math.max(0, posting - 1);
    releaseRail();
  });
}

interface VirtualDrag {
  kind: "group" | "row";
  id: string;
  fromVirtual: boolean;
  refusal?: VirtualRefusal;
  label: string;
  ghost: HTMLElement | null;
  pointerId: number;
  lastTarget: HTMLElement | null;
  x0: number;
  y0: number;
  started: boolean;
  sourceEl: HTMLElement | null;
  cleanup(): void;
}

function railRoot(): HTMLElement | null {
  return document.getElementById("rail");
}

function panel(): HTMLElement | null {
  const root = railRoot();
  return root ? root.querySelector<HTMLElement>(".rail-session-panel") : null;
}

function readStoredMode(): boolean {
  try {
    return parseVirtualViewMode(window.localStorage.getItem(VIRTUAL_VIEW_STORAGE_KEY));
  } catch {
    return false;
  }
}

function storeMode(on: boolean): void {
  try {
    window.localStorage.setItem(VIRTUAL_VIEW_STORAGE_KEY, serializeVirtualViewMode(on));
  } catch {
    /* storage may be unavailable in private/sandboxed contexts */
  }
}

function rowIsChild(row: HTMLElement): boolean {
  return !!row.closest(".rkids") || row.hasAttribute("data-stored-child") ||
    !!row.querySelector(".drgrip[data-stored-child]");
}

function rowIsEnded(row: HTMLElement): boolean {
  return row.classList.contains("ended") || row.classList.contains("archived");
}

function rowRefusal(row: HTMLElement): VirtualRefusal {
  if (rowIsChild(row)) return "child";
  if (rowIsEnded(row)) return "ended";
  if (!row.hasAttribute("data-veligible")) return "unadmitted";
  return "";
}

function dotClassFor(row: HTMLElement): string {
  const base = "vrow-dot hb";
  const classes = [base];
  if (row.querySelector(".hb.perm") || row.hasAttribute("data-ap")) classes.push("perm");
  if (row.querySelector(".hbr") || row.hasAttribute("data-busy")) classes.push("work");
  if (!rowIsEnded(row)) classes.push("live");
  return classes.join(" ");
}

function kidDotClassFor(row: HTMLElement): string {
  const classes = ["vkid-dot hb"];
  if (row.querySelector(".hb.perm") || row.hasAttribute("data-ap")) classes.push("perm");
  if (row.querySelector(".hbr") || row.hasAttribute("data-busy")) classes.push("work");
  if (!rowIsEnded(row)) classes.push("live");
  return classes.join(" ");
}

function directChildRows(phys: HTMLElement): HTMLElement[] {
  const rid = phys.getAttribute("data-rid") || "";
  const next = phys.nextElementSibling;
  if (!next || !next.classList.contains("rkids") || next.getAttribute("data-parent") !== rid) return [];
  const out: HTMLElement[] = [];
  for (const child of Array.from(next.children)) {
    if (child.classList.contains("rs") && child.getAttribute("data-rid")) out.push(child as HTMLElement);
  }
  return out;
}

function makeVKid(row: HTMLElement): HTMLElement {
  const kid = document.createElement("div");
  kid.className = "vkid";
  kid.setAttribute("data-vkid", row.getAttribute("data-rid") || "");
  const dot = document.createElement("span");
  dot.className = kidDotClassFor(row);
  dot.setAttribute("aria-hidden", "true");
  const link = document.createElement("a");
  link.className = "vkid-lbl";
  link.href = `/s/${encodeURIComponent(row.getAttribute("data-rid") || "")}`;
  const label = row.querySelector(".rid");
  link.textContent = label ? label.textContent || "" : row.getAttribute("data-rid") || "";
  kid.append(dot, link);
  return kid;
}

function syncChildren(vrow: HTMLElement, phys: HTMLElement): void {
  const kids = directChildRows(phys);
  let box = vrow.querySelector<HTMLElement>(".vkids");
  const toggle = vrow.querySelector<HTMLButtonElement>("[data-vkids-toggle]");
  if (!kids.length) {
    box?.remove();
    toggle?.remove();
    vrow.removeAttribute("data-kids");
    return;
  }
  if (!box) {
    box = document.createElement("div");
    box.className = "vkids";
    box.setAttribute("data-vkids", "");
    vrow.appendChild(box);
  }
  const existing = new Map<string, HTMLElement>();
  for (const node of Array.from(box.querySelectorAll<HTMLElement>(":scope > .vkid"))) {
    existing.set(node.getAttribute("data-vkid") || "", node);
  }
  const wanted = new Set<string>();
  for (const child of kids) {
    const rid = child.getAttribute("data-rid") || "";
    if (!rid) continue;
    wanted.add(rid);
    let node = existing.get(rid);
    if (!node) {
      node = makeVKid(child);
      box.appendChild(node);
    } else {
      const dot = node.querySelector(".vkid-dot");
      if (dot) dot.className = kidDotClassFor(child);
      const link = node.querySelector<HTMLAnchorElement>(".vkid-lbl");
      if (link) {
        const label = child.querySelector(".rid");
        link.textContent = label ? label.textContent || "" : rid;
        link.href = `/s/${encodeURIComponent(rid)}`;
      }
    }
  }
  for (const [rid, node] of existing) if (!wanted.has(rid)) node.remove();
  if (!toggle) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "kidtog";
    b.setAttribute("data-vkids-toggle", "");
    b.setAttribute("aria-expanded", "true");
    const source = phys.querySelector(".kidtog");
    if (source) {
      for (const node of Array.from(source.childNodes)) b.appendChild(node.cloneNode(true));
    } else {
      const count = document.createElement("span");
      count.className = "kn";
      count.textContent = String(kids.length);
      b.appendChild(count);
    }
    const line = vrow.querySelector(".vrow-line1");
    const hold = line?.querySelector(".holdbtn") || null;
    if (line) line.insertBefore(b, hold);
  }
  const button = vrow.querySelector<HTMLButtonElement>("[data-vkids-toggle]");
  if (button) {
    const count = button.querySelector(".kn");
    if (count) count.textContent = String(kids.length);
    button.setAttribute("title", window.wsTn ? window.wsTn("js.rail.virtual.kids", kids.length) : String(kids.length));
    button.setAttribute("aria-label", button.getAttribute("title") || "");
    button.setAttribute("aria-expanded", String(!vrow.classList.contains("kcol")));
  }
  vrow.setAttribute("data-kids", "1");
}

function vrowSignature(phys: HTMLElement, current: string): string {
  const label = phys.querySelector(".rid")?.textContent || phys.getAttribute("data-rid") || "";
  const kids = directChildRows(phys).map((child) => {
    const rid = child.getAttribute("data-rid") || "";
    const kidLabel = child.querySelector(".rid")?.textContent || rid;
    return `${rid}~${kidLabel}~${kidDotClassFor(child)}`;
  }).join("|");
  return [
    phys.hidden ? "1" : "0",
    label,
    dotClassFor(phys),
    phys.getAttribute("data-busy") || "",
    phys.getAttribute("data-active") || "",
    phys.getAttribute("data-ap") || "",
    phys.getAttribute("data-hire") || "",
    phys.classList.contains("cur") || (phys.getAttribute("data-rid") || "") === current ? "1" : "0",
    phys.getAttribute("data-vfolder") || "",
    phys.getAttribute("data-vbranch") || "",
    phys.getAttribute("data-vorigin") || "",
    kids,
  ].join("\u0001");
}

function syncVirtualRows(p: HTMLElement): void {
  const rows = Array.from(p.querySelectorAll<HTMLElement>(".vrow[data-vrid]"));
  const current = /^\/s\/([^/]+)$/.exec(location.pathname)?.[1] || "";
  const physByRid = new Map<string, HTMLElement>();
  for (const row of Array.from(p.querySelectorAll<HTMLElement>(".rs[data-rid]"))) {
    if (row.closest(".rended") || row.closest(".rkids")) continue;
    const rid = row.getAttribute("data-rid") || "";
    if (rid && !physByRid.has(rid)) physByRid.set(rid, row);
  }
  const visibleCounts = new Map<string, number>();
  for (const vrow of rows) {
    const rid = vrow.getAttribute("data-vrid") || "";
    const phys = physByRid.get(rid) || null;
    if (!phys || rowIsEnded(phys) || rowRefusal(phys)) {
      if (!vrow.hidden) vrow.hidden = true;
      vrowSignatures.delete(vrow);
      continue;
    }
    if (vrow.hidden) vrow.hidden = false;
    const group = vrow.closest<HTMLElement>(".vgroup[data-vgroup]");
    if (group) {
      const gid = group.getAttribute("data-vgroup") || "";
      visibleCounts.set(gid, (visibleCounts.get(gid) || 0) + 1);
    }
    const signature = vrowSignature(phys, current);
    if (vrowSignatures.get(vrow) === signature) continue;
    vrowSignatures.set(vrow, signature);
    const label = vrow.querySelector<HTMLAnchorElement>(".vrow-label");
    const physLabel = phys.querySelector(".rid");
    if (label) {
      label.textContent = physLabel ? physLabel.textContent || "" : rid;
      label.href = `/s/${encodeURIComponent(rid)}`;
    }
    const dot = vrow.querySelector(".vrow-dot");
    if (dot) dot.className = dotClassFor(phys);
    for (const attr of ["data-busy", "data-active", "data-ap", "data-hire"]) {
      const value = phys.getAttribute(attr);
      if (value !== null) vrow.setAttribute(attr, value);
      else vrow.removeAttribute(attr);
    }
    const cur = phys.classList.contains("cur") || rid === current;
    vrow.classList.toggle("cur", cur);
    if (label) {
      if (cur) label.setAttribute("aria-current", "page");
      else label.removeAttribute("aria-current");
    }
    const hold = vrow.querySelector<HTMLButtonElement>(".holdbtn[data-vreturn]");
    if (hold) {
      const title = hold.getAttribute("title") || t("js.rail.virtual.return");
      hold.setAttribute("aria-label", title);
    }
    const folder = vrow.querySelector<HTMLElement>(".vorg-folder");
    const folderText = phys.getAttribute("data-vfolder") || "";
    if (folder) folder.textContent = folderText;
    const branch = vrow.querySelector<HTMLElement>(".vorg-branch");
    const sep = vrow.querySelector<HTMLElement>(".vorg-sep");
    const branchText = phys.getAttribute("data-vbranch") || "";
    const origin = vrow.querySelector<HTMLElement>(".vrow-origin");
    if (origin) origin.setAttribute("title", phys.getAttribute("data-vorigin") || folderText);
    if (branch && branchText) {
      branch.textContent = branchText;
      branch.hidden = false;
      if (sep) sep.hidden = false;
    } else if (branch) {
      branch.hidden = true;
      if (sep) sep.hidden = true;
    }
    syncChildren(vrow, phys);
  }
  for (const group of Array.from(p.querySelectorAll<HTMLElement>(".vgroup[data-vgroup]"))) {
    const gid = group.getAttribute("data-vgroup") || "";
    const count = visibleCounts.get(gid) || 0;
    const badge = group.querySelector<HTMLElement>(".vg-count");
    if (badge) badge.textContent = String(count);
    const body = group.querySelector<HTMLElement>(".vg-body");
    if (!body) continue;
    const empty = body.querySelector<HTMLElement>(".vg-empty");
    if (count === 0 && !empty) {
      const note = document.createElement("div");
      note.className = "vg-empty";
      note.textContent = t("js.rail.virtual.empty");
      body.appendChild(note);
    } else if (count > 0 && empty) {
      empty.remove();
    }
  }
}

function rootRows(scope: HTMLElement): HTMLElement[] {
  return Array.from(scope.querySelectorAll<HTMLElement>(".rs[data-rid]")).filter(
    (row) => !row.closest(".rkids"),
  );
}

function hasBlockedContent(scope: HTMLElement): boolean {
  if (scope.querySelector(".rended .rs[data-rid]")) return true;
  for (const wt of Array.from(scope.querySelectorAll<HTMLElement>(".rwt[data-admission]"))) {
    if (wt.querySelector(".rs[data-rid]")) return true;
  }
  return false;
}

function syncPhysicalEmpty(p: HTMLElement): void {
  const workspaces = Array.from(p.querySelectorAll<HTMLElement>(".rws[data-ws]"));
  for (const ws of workspaces) {
    const rows = rootRows(ws);
    const eligible = rows.filter((row) => !row.closest(".rended") && row.hasAttribute("data-veligible"));
    const assigned = eligible.filter((row) => row.hasAttribute("data-vgroup"));
    const blocked = hasBlockedContent(ws);
    const allAssigned = eligible.length > 0 && assigned.length === eligible.length && !blocked;
    ws.classList.toggle("vassigned", allAssigned);
    if (allAssigned) ws.setAttribute("data-vallassigned", "1");
    else ws.removeAttribute("data-vallassigned");
    const wsbody = ws.querySelector<HTMLElement>(".wsbody");
    if (wsbody) {
      let note = wsbody.querySelector<HTMLElement>(":scope > .ws-note");
      if (allAssigned && !note) {
        note = document.createElement("div");
        note.className = "ws-note";
        note.textContent = t("js.rail.virtual.assigned_placeholder");
        wsbody.insertBefore(note, wsbody.firstChild);
      } else if (!allAssigned && note) {
        note.remove();
      }
    }
    ws.setAttribute("data-vlive", String(eligible.length));
    ws.setAttribute("data-vassigned", String(assigned.length));
    for (const wt of Array.from(ws.querySelectorAll<HTMLElement>(".rwt[data-g]"))) {
      const unadmitted = wt.hasAttribute("data-admission");
      const wtRows = rootRows(wt);
      const wtEligible = unadmitted
        ? []
        : wtRows.filter((row) => !row.closest(".rended") && row.hasAttribute("data-veligible"));
      const wtAssigned = wtEligible.filter((row) => row.hasAttribute("data-vgroup"));
      const wtBlocked = hasBlockedContent(wt);
      const wtAll = !unadmitted && wtEligible.length > 0 && wtAssigned.length === wtEligible.length && !wtBlocked;
      wt.classList.toggle("vassigned", wtAll);
      if (wtAll) wt.setAttribute("data-vallassigned", "1");
      else wt.removeAttribute("data-vallassigned");
    }
  }
}

function railIsVisible(): boolean {
  const rail = railRoot();
  if (!rail) return false;
  if (rail.closest("[hidden]")) return false;
  const root = document.documentElement;
  // Home docks the session rail at every width and keeps it visible even when
  // the session rail's saved drawer state is collapsed.
  if (root.hasAttribute("data-home-rail")) return true;
  if (root.getAttribute("data-rail-collapsed") === "true") return false;
  const wide = window.matchMedia ? window.matchMedia("(min-width: 1600px)").matches : true;
  return wide || root.classList.contains("rail-open");
}

function reapply(): void {
  const p = panel();
  if (!p) return;
  p.setAttribute("data-vmode", viewOn ? "on" : "off");
  const toggle = p.querySelector<HTMLButtonElement>("[data-vtoggle]");
  if (toggle) toggle.setAttribute("aria-pressed", String(viewOn));
  const vzone = p.querySelector<HTMLElement>("[data-vzone]");
  if (vzone) vzone.hidden = !viewOn;
  const vsep = p.querySelector<HTMLElement>("[data-vsep]");
  if (vsep) vsep.hidden = !viewOn;
  if (!viewOn) {
    pendingSync = false;
    holdDelegate?.cancel();
    return;
  }
  if (document.hidden || !railIsVisible()) {
    pendingSync = true;
    return;
  }
  pendingSync = false;
  syncPhysicalEmpty(p);
  syncVirtualRows(p);
}

function setViewMode(on: boolean): void {
  if (viewOn === on) return;
  viewOn = on;
  storeMode(on);
  if (!on) holdDelegate?.cancel();
  reapply();
}

function groupElements(p: HTMLElement): HTMLElement[] {
  return Array.from(p.querySelectorAll<HTMLElement>(".vgroup[data-vgroup]"));
}

function groupNames(p: HTMLElement, exceptName?: string): string[] {
  const out: string[] = [];
  for (const group of groupElements(p)) {
    const name = group.getAttribute("data-vname") || group.querySelector(".vg-name")?.textContent || "";
    if (exceptName !== undefined && name === exceptName) continue;
    out.push(name);
  }
  return out;
}

function groupElement(p: HTMLElement, id: string): HTMLElement | null {
  for (const group of groupElements(p)) {
    if (group.getAttribute("data-vgroup") === id) return group;
  }
  return null;
}

function closeForm(p: HTMLElement): void {
  for (const form of Array.from(p.querySelectorAll<HTMLElement>("[data-vgroup-form]"))) form.remove();
}

function openGroupForm(p: HTMLElement, opts: { mode: "create" | "rename"; id?: string; name?: string }): void {
  closeForm(p);
  const form = document.createElement("form");
  form.className = "newgroup";
  form.setAttribute("data-vgroup-form", opts.mode);
  if (opts.id) form.setAttribute("data-vgroup-id", opts.id);
  const input = document.createElement("input");
  input.type = "text";
  input.maxLength = VIRTUAL_GROUP_NAME_MAX;
  input.value = opts.name || "";
  input.placeholder = t("js.rail.virtual.name_placeholder");
  input.setAttribute("aria-label", t("js.rail.virtual.name_placeholder"));
  input.setAttribute("data-vgroup-name-input", "");
  const save = document.createElement("button");
  save.type = "submit";
  save.className = "go";
  save.textContent = t("js.rail.virtual.save");
  save.setAttribute("data-vgroup-save", "");
  const cancel = document.createElement("button");
  cancel.type = "button";
  cancel.textContent = t("js.rail.virtual.cancel");
  cancel.setAttribute("data-vgroup-cancel", "");
  form.append(input, save, cancel);
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const raw = trimGroupName(input.value);
    const refusal = validateGroupName(raw, groupNames(p, opts.mode === "rename" ? opts.name : undefined), opts.name);
    if (refusal) {
      toast(refusalText(refusal), "warn");
      input.focus();
      return;
    }
    const body: Record<string, unknown> = opts.mode === "create"
      ? { op: "create", name: raw }
      : { op: "rename", id: opts.id || "", name: raw };
    postBusy(body, ({ status, reply }) => {
      if (reply.applied === true && status === 200) {
        form.remove();
        toast(t("js.rail.virtual.saved"));
      } else {
        toast(refusalText(reply.reason, status), "warn");
      }
    });
  });
  cancel.addEventListener("click", () => {
    form.remove();
    releaseRail();
  });
  if (opts.mode === "create") {
    const intro = p.querySelector<HTMLElement>(".vzone-intro");
    const zone = p.querySelector<HTMLElement>("[data-vzone]");
    if (intro && intro.parentElement) intro.after(form);
    else zone?.appendChild(form);
  } else {
    const group = opts.id ? groupElement(p, opts.id) : null;
    if (!group) return;
    const head = group.querySelector(".vg-head");
    if (head && head.parentElement === group) head.after(form);
    else group.appendChild(form);
  }
  input.focus();
  input.select();
}

function deleteGroup(p: HTMLElement, id: string): void {
  const group = groupElement(p, id);
  if (!group) return;
  const count = group.querySelectorAll<HTMLElement>(".vrow[data-vrid]").length;
  const ask = (): Promise<boolean> => {
    const message = t("js.rail.virtual.delete_confirm");
    const opts = {
      accept: t("js.rail.virtual.delete"),
      cancel: t("js.rail.virtual.cancel"),
      tone: "danger" as const,
    };
    if (typeof window.wsConfirm === "function") {
      return window.wsConfirm(message, opts).then((ok) => !!ok, () => false);
    }
    return Promise.resolve(window.confirm(message));
  };
  const finish = (confirmed: boolean): void => {
    postBusy({ op: "delete", id, confirm: confirmed }, ({ status, reply }) => {
      if (reply.applied === true && status === 200) {
        toast(t("js.rail.virtual.saved"));
      } else if (!confirmed && reply.reason === "confirm") {
        ask().then((ok) => {
          if (ok) finish(true);
        });
      } else {
        toast(refusalText(reply.reason, status), "warn");
      }
    });
  };
  if (count > 0) {
    ask().then((ok) => {
      if (ok) finish(true);
    });
    return;
  }
  finish(false);
}

function startGroupEdit(p: HTMLElement, id: string): void {
  const group = groupElement(p, id);
  if (!group) return;
  const name = group.getAttribute("data-vname") || group.querySelector(".vg-name")?.textContent || "";
  openGroupForm(p, { mode: "rename", id, name });
}

function dropTargetAt(x: number, y: number): HTMLElement | null {
  const el = document.elementFromPoint(x, y);
  if (!el) return null;
  return el.closest<HTMLElement>(".vgroup[data-vgroup]");
}

function clearDropHighlights(p: HTMLElement): void {
  for (const el of Array.from(p.querySelectorAll(".drop-target, .drop-before, .drop-after"))) {
    el.classList.remove("drop-target", "drop-before", "drop-after");
  }
}

const RD_SLOP = 5;

function suppressNextClick(): void {
  dragClickSuppress = true;
  setTimeout(() => { dragClickSuppress = false; }, 0);
}

function releaseAfterClick(): void {
  setTimeout(releaseRail, 0);
}

function placeGhost(ghost: HTMLElement, x: number, y: number): void {
  ghost.style.left = `${x}px`;
  ghost.style.top = `${y}px`;
}

function startRowDrag(p: HTMLElement, target: HTMLElement, e: PointerEvent): void {
  if (drag) return;
  if (e.button !== 0 || e.isPrimary === false) return;
  const vrow = target.closest<HTMLElement>(".vrow[data-vrid]");
  const rs = target.closest<HTMLElement>(".rs[data-rid]");
  if (!vrow && !rs) return;
  const row = vrow || rs!;
  const rid = row.getAttribute(vrow ? "data-vrid" : "data-rid") || "";
  if (!rid) return;
  let refusal: VirtualRefusal = "";
  if (rs) refusal = rowRefusal(rs);
  const labelEl = row.querySelector(".vrow-label, .rid");
  const label = labelEl ? labelEl.textContent || rid : rid;
  const move = (ev: PointerEvent): void => {
    if (!drag || ev.pointerId !== drag.pointerId) return;
    if (!drag.started) {
      if (Math.abs(ev.clientX - drag.x0) <= RD_SLOP && Math.abs(ev.clientY - drag.y0) <= RD_SLOP) return;
      ev.preventDefault();
      drag.started = true;
      const ghost = document.createElement("div");
      ghost.className = "vghost";
      if (refusal) ghost.classList.add("refuse");
      ghost.textContent = label;
      ghost.setAttribute("data-hint", refusal ? refusalText(refusal) : t("js.rail.virtual.drag_hint"));
      document.body.appendChild(ghost);
      drag.ghost = ghost;
      if (drag.sourceEl) drag.sourceEl.classList.add("dragging");
      const sel = window.getSelection && window.getSelection();
      if (sel && sel.removeAllRanges) sel.removeAllRanges();
    }
    const ghost = drag.ghost;
    if (!ghost) return;
    placeGhost(ghost, ev.clientX, ev.clientY);
    clearDropHighlights(p);
    if (drag.refusal) return;
    const group = dropTargetAt(ev.clientX, ev.clientY);
    drag.lastTarget = group;
    if (!group) return;
    group.classList.add("drop-target");
    const targetRow = (document.elementFromPoint(ev.clientX, ev.clientY)?.closest<HTMLElement>(".vrow[data-vrid]")) || null;
    if (targetRow && targetRow !== vrow && group.contains(targetRow)) {
      const rect = targetRow.getBoundingClientRect();
      const after = ev.clientY > rect.top + rect.height / 2;
      targetRow.classList.add(after ? "drop-after" : "drop-before");
      drag.lastTarget = targetRow;
    }
  };
  const finish = (ev: PointerEvent | null, cancelled: boolean): void => {
    if (!drag) return;
    if (ev && ev.pointerId !== drag.pointerId) return;
    const state = drag;
    state.cleanup();
    drag = null;
    state.ghost?.remove();
    state.sourceEl?.classList.remove("dragging");
    clearDropHighlights(p);
    if (!state.started) {
      releaseAfterClick();
      return;
    }
    suppressNextClick();
    if (cancelled || !ev) {
      releaseRail();
      return;
    }
    if (state.refusal) {
      toast(refusalText(state.refusal), "warn");
      releaseRail();
      return;
    }
    const group = dropTargetAt(ev.clientX, ev.clientY);
    if (!group) {
      releaseRail();
      return;
    }
    const gid = group.getAttribute("data-vgroup") || "";
    if (!gid) {
      releaseRail();
      return;
    }
    const body: Record<string, unknown> = { rid, group: gid };
    const targetRow = document.elementFromPoint(ev.clientX, ev.clientY)?.closest<HTMLElement>(".vrow[data-vrid]") || null;
    if (targetRow && group.contains(targetRow) && targetRow !== vrow) {
      const ref = targetRow.getAttribute("data-vrid") || "";
      const rect = targetRow.getBoundingClientRect();
      const after = ev.clientY > rect.top + rect.height / 2;
      body.op = "move";
      if (ref) {
        if (after) body.after = ref;
        else body.before = ref;
      }
    } else if (vrow) {
      body.op = "move";
    } else {
      body.op = "assign";
    }
    postBusy(body, ({ status, reply }) => {
      if (reply.applied === true && status === 200) toast(t("js.rail.virtual.saved"));
      else toast(refusalText(reply.reason, status), "warn");
    });
  };
  const onMove = (ev: PointerEvent): void => move(ev);
  const onUp = (ev: PointerEvent): void => finish(ev, false);
  const onCancel = (ev: PointerEvent): void => finish(ev, true);
  const onKey = (ev: KeyboardEvent): void => {
    if (ev.key !== "Escape" || !drag) return;
    ev.preventDefault();
    ev.stopPropagation();
    finish(null, true);
  };
  window.addEventListener("pointermove", onMove, true);
  window.addEventListener("pointerup", onUp, true);
  window.addEventListener("pointercancel", onCancel, true);
  window.addEventListener("keydown", onKey, true);
  drag = {
    kind: "row",
    id: rid,
    fromVirtual: !!vrow,
    refusal,
    label,
    ghost: null,
    pointerId: e.pointerId,
    lastTarget: null,
    x0: e.clientX,
    y0: e.clientY,
    started: false,
    sourceEl: vrow || null,
    cleanup(): void {
      window.removeEventListener("pointermove", onMove, true);
      window.removeEventListener("pointerup", onUp, true);
      window.removeEventListener("pointercancel", onCancel, true);
      window.removeEventListener("keydown", onKey, true);
    },
  };
}

function startGroupDrag(p: HTMLElement, head: HTMLElement, e: PointerEvent): void {
  if (drag) return;
  if (e.button !== 0 || e.isPrimary === false) return;
  if ((e.target as HTMLElement | null)?.closest("button, input, form")) return;
  const group = head.closest<HTMLElement>(".vgroup[data-vgroup]");
  if (!group) return;
  const id = group.getAttribute("data-vgroup") || "";
  const name = group.getAttribute("data-vname") || group.querySelector(".vg-name")?.textContent || id;
  const move = (ev: PointerEvent): void => {
    if (!drag || ev.pointerId !== drag.pointerId) return;
    if (!drag.started) {
      if (Math.abs(ev.clientX - drag.x0) <= RD_SLOP && Math.abs(ev.clientY - drag.y0) <= RD_SLOP) return;
      ev.preventDefault();
      drag.started = true;
      const ghost = document.createElement("div");
      ghost.className = "vghost";
      ghost.textContent = name;
      ghost.setAttribute("data-hint", t("js.rail.virtual.reorder"));
      document.body.appendChild(ghost);
      drag.ghost = ghost;
      group.classList.add("dragging");
      const sel = window.getSelection && window.getSelection();
      if (sel && sel.removeAllRanges) sel.removeAllRanges();
    }
    const ghost = drag.ghost;
    if (!ghost) return;
    placeGhost(ghost, ev.clientX, ev.clientY);
    clearDropHighlights(p);
    const target = dropTargetAt(ev.clientX, ev.clientY);
    if (target && target !== group) target.classList.add("drop-target");
    drag.lastTarget = target;
  };
  const finish = (ev: PointerEvent | null, cancelled: boolean): void => {
    if (!drag) return;
    if (ev && ev.pointerId !== drag.pointerId) return;
    const state = drag;
    state.cleanup();
    drag = null;
    state.ghost?.remove();
    group.classList.remove("dragging");
    clearDropHighlights(p);
    if (!state.started) {
      releaseAfterClick();
      return;
    }
    suppressNextClick();
    if (cancelled || !ev) {
      releaseRail();
      return;
    }
    const target = dropTargetAt(ev.clientX, ev.clientY);
    if (!target || target === group) {
      releaseRail();
      return;
    }
    const targetId = target.getAttribute("data-vgroup") || "";
    const rect = target.getBoundingClientRect();
    const after = ev.clientY > rect.top + rect.height / 2;
    const body: Record<string, unknown> = { op: "reorder", id };
    if (after) body.after = targetId;
    else body.before = targetId;
    postBusy(body, ({ status, reply }) => {
      if (reply.applied === true && status === 200) toast(t("js.rail.virtual.saved"));
      else toast(refusalText(reply.reason, status), "warn");
    });
  };
  const onMove = (ev: PointerEvent): void => move(ev);
  const onUp = (ev: PointerEvent): void => finish(ev, false);
  const onCancel = (ev: PointerEvent): void => finish(ev, true);
  const onKey = (ev: KeyboardEvent): void => {
    if (ev.key !== "Escape" || !drag) return;
    ev.preventDefault();
    ev.stopPropagation();
    finish(null, true);
  };
  window.addEventListener("pointermove", onMove, true);
  window.addEventListener("pointerup", onUp, true);
  window.addEventListener("pointercancel", onCancel, true);
  window.addEventListener("keydown", onKey, true);
  drag = {
    kind: "group",
    id,
    fromVirtual: true,
    label: name,
    ghost: null,
    pointerId: e.pointerId,
    lastTarget: null,
    x0: e.clientX,
    y0: e.clientY,
    started: false,
    sourceEl: group,
    cleanup(): void {
      window.removeEventListener("pointermove", onMove, true);
      window.removeEventListener("pointerup", onUp, true);
      window.removeEventListener("pointercancel", onCancel, true);
      window.removeEventListener("keydown", onKey, true);
    },
  };
}

function onPointerDown(e: PointerEvent): void {
  if (!viewOn) return;
  const p = panel();
  if (!p) return;
  const target = e.target as HTMLElement | null;
  if (!target) return;
  const head = target.closest<HTMLElement>(".vg-head");
  if (head && p.contains(head)) {
    if (target.closest("button, input, form")) return;
    e.stopPropagation();
    startGroupDrag(p, head, e);
    return;
  }
  const grip = target.closest<HTMLElement>(".drgrip");
  if (grip) {
    const vrow = grip.closest<HTMLElement>(".vrow[data-vrid]");
    const rs = grip.closest<HTMLElement>(".rs[data-rid]");
    if (!vrow && !rs) return;
    e.stopPropagation();
    startRowDrag(p, grip, e);
    return;
  }
  if (e.pointerType === "touch" || e.button !== 0 || e.isPrimary === false) return;
  if (target.closest("button, input, textarea, select, [contenteditable], .vkids, .vkid")) return;
  const vrow = target.closest<HTMLElement>(".vrow[data-vrid]");
  if (!vrow || !p.contains(vrow)) return;
  startRowDrag(p, target, e);
}

function onDragClickCapture(e: MouseEvent): void {
  if (!dragClickSuppress) return;
  e.preventDefault();
  e.stopPropagation();
}

function assignDrop(rid: string, gid: string, ref: string, after: boolean): void {
  if (!rid || !gid) return;
  const body: Record<string, unknown> = { rid, group: gid };
  if (ref) {
    body.op = "move";
    if (after) body.after = ref;
    else body.before = ref;
  } else {
    body.op = "assign";
  }
  postBusy(body, ({ status, reply }) => {
    if (reply.applied === true && status === 200) toast(t("js.rail.virtual.saved"));
    else toast(refusalText(reply.reason, status), "warn");
  });
}

function menuItems(row: Element): RailVirtualMenuEntry[] {
  const p = panel();
  if (!p) return [];
  const rs = row.closest<HTMLElement>(".rs[data-rid]");
  const vrow = row.closest<HTMLElement>(".vrow[data-vrid]");
  const el = rs || vrow;
  if (!el) return [];
  const rid = el.getAttribute(rs ? "data-rid" : "data-vrid") || "";
  const refusal: VirtualRefusal = rs ? rowRefusal(rs) : "";
  const items: RailVirtualMenuEntry[] = [];
  const label = t("js.rail.virtual.group_menu");
  if (refusal) {
    items.push({ label, disabled: true, reason: refusalText(refusal), run: () => toast(refusalText(refusal), "warn") });
    return items;
  }
  const groups = groupElements(p);
  if (!groups.length) {
    items.push({ label, disabled: true, reason: t("js.rail.virtual.group_menu_none") });
    return items;
  }
  const current = rs?.getAttribute("data-vgroup") || vrow?.getAttribute("data-vgroup") || "";
  for (const group of groups) {
    const gid = group.getAttribute("data-vgroup") || "";
    const name = group.getAttribute("data-vname") || group.querySelector(".vg-name")?.textContent || gid;
    items.push({
      label: name,
      checked: gid === current,
      run: () => {
        postBusy({ op: "assign", rid, group: gid }, ({ status, reply }) => {
          if (reply.applied === true && status === 200) toast(t("js.rail.virtual.saved"));
          else toast(refusalText(reply.reason, status), "warn");
        });
      },
    });
  }
  if (current) {
    items.push({
      label: t("js.rail.virtual.return"),
      run: () => {
        postBusy({ op: "unassign", rid }, ({ status, reply }) => {
          if (reply.applied === true && status === 200) toast(t("js.rail.virtual.returned"));
          else toast(refusalText(reply.reason, status), "warn");
        });
      },
    });
  }
  return items;
}

function onClick(e: MouseEvent): void {
  const target = e.target as HTMLElement | null;
  if (!target) return;
  const root = railRoot();
  if (!root || !root.contains(target)) return;
  const p = panel();
  if (!p) return;
  const toggle = target.closest<HTMLButtonElement>("[data-vtoggle]");
  if (toggle) {
    e.preventDefault();
    setViewMode(!viewOn);
    return;
  }
  const add = target.closest<HTMLElement>("[data-vgroup-add]");
  if (add) {
    e.preventDefault();
    openGroupForm(p, { mode: "create" });
    return;
  }
  const cancel = target.closest<HTMLElement>("[data-vgroup-cancel]");
  if (cancel) {
    e.preventDefault();
    cancel.closest("[data-vgroup-form]")?.remove();
    releaseRail();
    return;
  }
  const rename = target.closest<HTMLElement>("[data-vgroup-rename]");
  if (rename) {
    e.preventDefault();
    startGroupEdit(p, rename.getAttribute("data-vgroup-rename") || "");
    return;
  }
  const del = target.closest<HTMLElement>("[data-vgroup-delete]");
  if (del) {
    e.preventDefault();
    deleteGroup(p, del.getAttribute("data-vgroup-delete") || "");
    return;
  }
  const kid = target.closest<HTMLElement>("[data-vkids-toggle]");
  if (kid) {
    e.preventDefault();
    const vrow = kid.closest<HTMLElement>(".vrow");
    if (!vrow) return;
    const collapsed = vrow.classList.toggle("kcol");
    kid.setAttribute("aria-expanded", String(!collapsed));
  }
}

function setupHold(): void {
  const root = railRoot();
  const api = window.WsHoldConfirm;
  if (!root || !api || typeof api.delegate !== "function") return;
  holdDelegate?.destroy();
  holdDelegate = api.delegate(root, ".holdbtn[data-vreturn]", {
    duration: VIRTUAL_HOLD_MS,
    mode: "radial",
    onConfirm(el) {
      const rid = el.getAttribute("data-vreturn") || "";
      if (!rid) {
        releaseRail();
        return;
      }
      postBusy({ op: "unassign", rid }, ({ status, reply }) => {
        if (reply.applied === true && status === 200) toast(t("js.rail.virtual.returned"));
        else toast(refusalText(reply.reason, status), "warn");
      });
    },
    onCancel() {
      releaseRail();
    },
  });
}

function init(): void {
  if (initialized) return;
  const root = railRoot();
  if (!root) return;
  initialized = true;
  viewOn = readStoredMode();
  root.addEventListener("click", onClick);
  root.addEventListener("click", onDragClickCapture, true);
  root.addEventListener("pointerdown", onPointerDown, true);
  setupHold();
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) holdDelegate?.cancel();
    else if (viewOn) reapply();
  });
  const syncPending = (): void => {
    if (pendingSync && viewOn) reapply();
  };
  if (typeof MutationObserver !== "undefined") {
    const observer = new MutationObserver(syncPending);
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-rail-collapsed", "data-home-rail"] });
    observer.observe(root, { attributes: true, attributeFilter: ["hidden", "class"] });
  }
  window.addEventListener("resize", syncPending);
  reapply();
  window.WsRailVirtual = {
    reapply,
    busy: () => !!drag || posting > 0 || !!(panel()?.querySelector("[data-vgroup-form]")),
    toggle(on?: boolean) {
      setViewMode(typeof on === "boolean" ? on : !viewOn);
    },
    viewOn: () => viewOn,
    menuItems,
    assignDrop,
  };
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", init, { once: true });
} else {
  init();
}
