import {
  VIRTUAL_VIEW_STORAGE_KEY,
  parseVirtualViewMode,
  serializeVirtualViewMode,
  type VirtualRefusal,
} from "./rail-virtual-groups-model.ts";

interface VirtualReply {
  applied?: boolean;
  reason?: string;
  gen?: number;
}

export interface HoldDelegate {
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

export interface RailVirtualMenuEntry {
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

export function t(key: string, fallback?: string): string {
  const fn = window.wsT;
  if (typeof fn === "function") {
    const value = fn(key);
    if (typeof value === "string" && value && value !== key) return value;
  }
  return fallback ?? key;
}

export function toast(message: string, kind = "info"): void {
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

export function refusalText(reason: string | undefined, status?: number): string {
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


let posting = 0;
const vrowSignatures = new WeakMap<HTMLElement, string>();

export function isPosting(): boolean {
  return posting > 0;
}

export function releaseRail(): void {
  try {
    window.wsRailRelease?.();
  } catch {
    /* the classic rail script may not be loaded on a minimal page */
  }
}

export function postBusy(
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

export function railRoot(): HTMLElement | null {
  return document.getElementById("rail");
}

export function panel(): HTMLElement | null {
  const root = railRoot();
  return root ? root.querySelector<HTMLElement>(".rail-session-panel") : null;
}

export function readStoredMode(): boolean {
  try {
    return parseVirtualViewMode(window.localStorage.getItem(VIRTUAL_VIEW_STORAGE_KEY));
  } catch {
    return false;
  }
}

export function storeMode(on: boolean): void {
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

export function rowRefusal(row: HTMLElement): VirtualRefusal {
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

export function syncVirtualRows(p: HTMLElement): void {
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

export function syncPhysicalEmpty(p: HTMLElement): void {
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
