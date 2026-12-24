import {
  VIRTUAL_GROUP_DELETE_HOLD_MS,
  VIRTUAL_GROUP_NAME_MAX,
  VIRTUAL_HOLD_MS,
  trimGroupName,
  validateGroupName,
  type VirtualRefusal,
} from "./lib/rail-virtual-groups-model.ts";
import {
  isPosting,
  panel,
  postBusy,
  railRoot,
  readStoredMode,
  refusalText,
  releaseRail,
  rowRefusal,
  storeMode,
  syncPhysicalEmpty,
  syncVirtualRows,
  t,
  toast,
  type HoldDelegate,
  type RailVirtualMenuEntry,
} from "./lib/rail-virtual-groups-dom.ts";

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

let viewOn = false;
let holdDelegate: HoldDelegate | null = null;
let deleteHoldDelegate: HoldDelegate | null = null;
let drag: VirtualDrag | null = null;
let dragClickSuppress = false;
let initialized = false;
let pendingSync = false;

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
    deleteHoldDelegate?.cancel();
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
  if (!on) {
    holdDelegate?.cancel();
    deleteHoldDelegate?.cancel();
  }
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
  if (!groupElement(p, id)) {
    releaseRail();
    return;
  }
  postBusy({ op: "delete", id, confirm: true }, ({ status, reply }) => {
    if (reply.applied === true && status === 200) {
      toast(t("js.rail.virtual.saved"));
    } else {
      toast(refusalText(reply.reason, status), "warn");
    }
  });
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
  deleteHoldDelegate?.destroy();
  deleteHoldDelegate = api.delegate(root, ".vg-act[data-vgroup-delete]", {
    duration: VIRTUAL_GROUP_DELETE_HOLD_MS,
    mode: "radial",
    onConfirm(el) {
      const p = panel();
      const id = el.getAttribute("data-vgroup-delete") || "";
      if (!p || !id) {
        releaseRail();
        return;
      }
      deleteGroup(p, id);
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
    if (document.hidden) {
      holdDelegate?.cancel();
      deleteHoldDelegate?.cancel();
    } else if (viewOn) {
      reapply();
    }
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
    busy: () => !!drag || isPosting() || !!(panel()?.querySelector("[data-vgroup-form]")),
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
