import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { createContext, Script } from "node:vm";
import { mount } from "./rail-session-migrate.ts";
import type { MigrateOpenDetail } from "./rail-session-migrate.ts";
import { PREVIEW_ROUTE } from "./rail-session-migrate-model.ts";
import { planLabelPlacement } from "./rail-label-folders.ts";
import type { LabelEffect, LabelSource } from "./rail-label-folders.ts";

const { readAssetSource } = createRequire(import.meta.url)(
  "../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };

function asset(filename: string) {
  return new Script(readAssetSource("wsdashboard", filename), { filename });
}

const rail = asset("rail.js");
const rowMenu = asset("dashboard-rail-row-menu.js");
const interactions = asset("dashboard-rail-interactions.js");

// Only the delegated listeners are fired here. The real rail helpers read the
// row, grip, group and admission facts from the tree below.
class Element {
  tag = "";
  textContent = "";
  parentNode: Element | null = null;
  children: Element[] = [];
  hidden = false;
  open = false;
  style = { setProperty(name: string, value: string) { Object.assign(this, { [name]: value }); } };
  attrs = new Map<string, string>();
  events = new Map<string, Array<(e: unknown) => void>>();
  classes = new Set<string>();
  classList = {
    contains: (c: string) => this.classes.has(c),
    add: (c: string) => this.classes.add(c),
    remove: (c: string) => this.classes.delete(c),
    toggle: (c: string, on: boolean) => on ? this.classes.add(c) : this.classes.delete(c),
  };
  get className() { return [...this.classes].join(" "); }
  set className(value: string) { this.classes = new Set(value.split(/\s+/).filter(Boolean)); }
  get isConnected(): boolean { return this.tag === "body" || !!this.parentNode?.isConnected; }
  get nextSibling(): Element | null {
    const siblings = this.parentNode?.children ?? [];
    return siblings[siblings.indexOf(this) + 1] ?? null;
  }
  insertBefore(child: Element, ref: Element | null) {
    if (child.parentNode) child.parentNode.children = child.parentNode.children.filter((x) => x !== child);
    child.parentNode = this;
    this.children.splice(ref ? this.children.indexOf(ref) : this.children.length, 0, child);
    return child;
  }
  appendChild(child: Element) { return this.insertBefore(child, null); }
  add(cls: string, attrs: Record<string, string> = {}) {
    const child = this.appendChild(mk("div", cls));
    for (const [key, value] of Object.entries(attrs)) child.setAttribute(key, value);
    return child;
  }
  setAttribute(k: string, v: string) { this.attrs.set(k, v); }
  getAttribute(k: string) { return this.attrs.get(k) ?? null; }
  hasAttribute(k: string) { return this.attrs.has(k); }
  removeAttribute(k: string) { this.attrs.delete(k); }
  matches(selector: string): boolean {
    return selector.split(",").some((part) => {
      const s = part.trim();
      if (s === '.drgrip[data-host="1"]') return this.classes.has("drgrip") && this.getAttribute("data-host") === "1";
      const attr = /^([^[]+)\[([^\]=]+)(?:="([^"]*)")?\]$/.exec(s);
      if (attr) {
        const [, base = "", attrName = "", attrValue] = attr;
        const okBase = base.startsWith(".") ? base.slice(1).split(".").every((c) => this.classes.has(c)) : base === this.tag;
        if (!okBase) return false;
        return attrValue === undefined ? this.hasAttribute(attrName) : this.getAttribute(attrName) === attrValue;
      }
      return s.startsWith(".") ? s.slice(1).split(".").every((c) => this.classes.has(c)) : s === this.tag;
    });
  }
  closest(selector: string): Element | null {
    return this.matches(selector) ? this : this.parentNode?.closest(selector) ?? null;
  }
  contains(node: Element | null): boolean {
    return !!node && (node === this || this.contains(node.parentNode));
  }
  querySelectorAll(selector: string): Element[] {
    return this.children.flatMap((c) => [...(c.matches(selector) ? [c] : []), ...c.querySelectorAll(selector)]);
  }
  querySelector(selector: string) { return this.querySelectorAll(selector)[0] ?? null; }
  getBoundingClientRect() { return { left: 0, top: 0, right: 200, bottom: 300, width: 200, height: 300 }; }
  addEventListener(type: string, listener: (e: unknown) => void) {
    const list = this.events.get(type) ?? [];
    list.push(listener);
    this.events.set(type, list);
  }
  fire(type: string, target: Element = this, props = {}) {
    const e = { type, target, preventDefault() {}, stopPropagation() {}, ...props };
    for (const listener of this.events.get(type) ?? []) listener(e);
  }
  captured: number | null = null;
  setPointerCapture(id: number) { this.captured = id; }
  releasePointerCapture(id: number) { if (this.captured === id) this.captured = null; }
  focus() {}
  showModal() { this.open = true; }
  close() { this.open = false; this.fire("close"); }
}

function mk(tag: string, className = "", textContent = "") {
  return Object.assign(new Element(), { tag, className, textContent });
}

type Row = "lead" | "child" | "CLI" | "retired" | "archived" | "deleted" | "remote";

function harness(kind: Row = "lead", opts: { plain?: boolean } = {}) {
  const win = mk("window") as Element & { WsLabelFolders?: unknown };
  const body = mk("body");
  const root = body.add("dashboard", { "data-can-control": "1" });
  if (kind !== "remote") root.setAttribute("data-sysopen", "1");
  const railEl = root.add("rail");
  const src = railEl.add("rws", { "data-ws": "/alpha" });
  const list = opts.plain ? src.add("rsessions") : src.add("rwt", { "data-g": "/alpha/main" }).add("rsessions");
  const parent = kind === "child" ? list.add("rkids", { "data-parent": "parent" }) : list;
  const row = parent.add("rs", { "data-rid": "lead-a" });
  if (kind === "archived") row.classList.add("archived");
  if (kind === "deleted") row.classList.add("ended");
  const link = row.add("rl");
  const grip = row.add("drgrip", { "data-host": kind === "CLI" ? "0" : "1", "data-retired": kind === "retired" ? "1" : "0" });
  const dest = railEl.add("rws", { "data-ws": "/beta" });
  let over = dest;
  const doc = Object.assign(mk("document"), { body, defaultView: win, createElement: mk, elementFromPoint: () => over });
  const opens: MigrateOpenDetail[] = [];
  const requests: string[] = [];
  const layouts: object[] = [];
  const api = mount(doc as unknown as Document, {
    t: (key) => key,
    fetch: async (url) => {
      requests.push(url);
      return { status: 200, text: async () => JSON.stringify({ reply_id: "lead-a", eligible: true }) };
    },
  });
  assert.ok(api);
  const open = api.open;
  api.open = (detail) => { opens.push(detail); open(detail); };

  const tasks = new Map<number, () => void>();
  let timer = 0;
  const ctx = createContext({
    window: win, doc, railEl, root, mk, shell: false, rp: {}, rpRow: null, rdrag: null,
    railSaving: 0, railEditing: () => false,
    railBtn: null, rscrim: null, RAIL_WIDE: null, topEl: null, botBarEl: null, memoPad: null,
    RAIL_SCROLL_KEY: "", load: () => null, region: () => railEl, $: () => railEl,
    q: (selector: string, node: Element) => node.querySelectorAll(selector),
    wsT: (key: string) => key, railName: () => "Lead A", toast() {},
    rpPop: () => mk("div", "rpop"),
    rpBtn: (cls: string) => mk("button", cls), rpId: () => "menu",
    gIcon: () => mk("span", "i"),
    rpSessMake: () => ({ el: mk("div"), life: mk("div"), open() {}, close() {} }),
    railPopClose() { if (ctx.rp.P) ctx.rp.P.el.hidden = true; ctx.rp = {}; },
    railPopPlace() {}, railPopRootState() {}, railOpen() {}, railMarks() {}, railRelease() {}, layoutImport() {},
    layoutSave: (op: object) => layouts.push(op),
    railPost: (url: string) => requests.push(url),
    setTimeout(fn: () => void, ms: number) {
      assert.equal(ms, 0, "only immediate drag cleanup is scheduled");
      tasks.set(++timer, fn);
      return timer;
    },
    clearTimeout(id: number) { tasks.delete(id); },
  });
  rail.runInContext(ctx);
  ctx.WsRail = ctx.window.WsRail;
  rowMenu.runInContext(ctx);
  interactions.runInContext(ctx);

  function menu() {
    railEl.fire("contextmenu", link, { clientX: 20, clientY: 30 });
    const pop = body.querySelector(".rmenu");
    assert.ok(pop && !pop.hidden);
    return pop.querySelectorAll(".rmmig");
  }
  const pointer = { pointerId: 8, pointerType: "mouse", isPrimary: true, button: 0, clientX: 20, clientY: 250 };
  function drag(target: Element) {
    over = target;
    railEl.fire("pointerdown", grip, { ...pointer, clientY: 10 });
    doc.fire("pointermove", row, { ...pointer, buttons: 1 });
    assert.equal(row.captured, pointer.pointerId);
    assert.equal(row.classList.contains("rdrag"), true);
    assert.equal(opens.length, 0, "hover alone does not open the dialog");
  }
  function release(type = "pointerup") {
    doc.fire(type, row, pointer);
    for (const run of tasks.values()) run();
    tasks.clear();
    assert.equal(row.captured, null);
    assert.equal(row.classList.contains("rdrag"), false);
    assert.equal(root.classList.contains("rdragging"), false);
    assert.equal(railEl.querySelector(".d-rmig-target"), null);
    assert.equal(body.querySelector(".drhint")?.hidden ?? true, true);
  }
  function checkOpen(mode: "move" | "clone", workspace?: string, worktree?: string) {
    assert.equal(opens.length, 1);
    const detail = opens[0];
    assert.ok(detail);
    assert.deepEqual([detail.rid, detail.label, detail.mode, detail.workspace, detail.worktree],
      ["lead-a", "Lead A", mode, workspace, worktree]);
    const dialog = body.querySelector(".rmigdlg");
    assert.equal(dialog?.open, true);
    assert.equal(dialog?.getAttribute("data-mode"), mode);
    assert.deepEqual(requests, [PREVIEW_ROUTE]);
    assert.deepEqual(layouts, []);
    api?.close();
  }
  return { src, dest, win, ctx, list, menu, drag, release, checkOpen, opens, layouts, requests };
}

for (const mode of ["move", "clone"] as const) {
  test("row menu opens the " + mode + " dialog without a drop target", () => {
    const h = harness();
    const buttons = h.menu();
    assert.equal(buttons.length, 2);
    const button = buttons.find((b) => b.querySelector(".rmt")?.textContent === "js.rail.mig.menu." + mode);
    assert.ok(button);
    button.fire("click");
    h.checkOpen(mode);
  });
}

for (const kind of ["child", "CLI", "retired", "archived", "deleted", "remote"] as const) {
  test(kind + " rows have no migration items and cannot migrate by drag", () => {
    const h = harness(kind);
    assert.equal(h.menu().length, 0);
    h.drag(h.dest);
    assert.equal(h.dest.classList.contains("d-rmig-target"), false);
    h.release();
    assert.deepEqual(h.opens, []);
    assert.deepEqual(h.requests, []);
    assert.deepEqual(h.layouts, []);
  });
}

for (const [workspace, worktree] of [["/beta", ""], ["/beta", "/beta/feature"], ["/alpha", "/alpha/other"]] as const) {
  test("pointer release opens Move for " + (worktree || workspace) + " without saving layout", () => {
    const h = harness();
    const ws = workspace === "/alpha" ? h.src : h.dest;
    const group = worktree ? ws.add("rwt", { "data-g": worktree, "data-admission": "admitted" }) : ws;
    h.drag(group.add(worktree ? "wthd" : "wsbar"));
    assert.equal(group.classList.contains("d-rmig-target"), true);
    h.release();
    h.checkOpen("move", workspace, worktree);
  });
}

test("pointer cancellation clears the migration mark without dispatching", () => {
  const h = harness();
  h.drag(h.dest);
  assert.equal(h.dest.classList.contains("d-rmig-target"), true);
  h.release("pointercancel");
  assert.deepEqual(h.opens, []);
  assert.deepEqual(h.requests, []);
  assert.deepEqual(h.layouts, []);
});

for (const admission of ["pending", "rejected"]) {
  test(admission + " worktrees cannot dispatch a migration to their workspace", () => {
    const h = harness();
    const group = h.dest.add("rwt", { "data-g": "/beta/stale", "data-admission": admission });
    h.drag(group);
    h.release();
    assert.deepEqual(h.opens, []);
    assert.deepEqual(h.requests, []);
    assert.deepEqual(h.layouts, []);
  });
}

test("a same-group reorder reaches railLabelDrop through the planner without opening migration", () => {
  const h = harness();
  const source = h.list.children.find((row) => row.getAttribute("data-rid") === "lead-a");
  assert.ok(source);
  source.add("drren", { "data-label": "Lead A" });
  const target = h.list.add("rs", { "data-rid": "lead-b" });
  target.add("drren", { "data-label": "Lead B" });
  const drops: Array<{ item: Element; request: LabelEffect }> = [];
  h.ctx.railLabelDrop = (item: Element, request: LabelEffect) => drops.push({ item, request });
  h.win.WsLabelFolders = {
    drag(item: Element, box: Element) {
      const rows = box.children
        .filter((row) => row.classList.contains("rs"))
        .map((row) => ({
          rid: row.getAttribute("data-rid") ?? "",
          label: row.querySelector(".drren")?.getAttribute("data-label") ?? "",
        }));
      const sourceLabel: LabelSource = {
        kind: "top",
        rid: item.getAttribute("data-rid") ?? "",
        label: item.querySelector(".drren")?.getAttribute("data-label") ?? "",
      };
      return {
        place(ref: string, after: boolean) {
          const plan = planLabelPlacement(rows, sourceLabel, { kind: "row", rid: ref, after });
          assert.equal(plan.allowed, true);
          assert.equal(plan.noop, false);
          return { transfer: plan };
        },
        mountRoot() {},
        stale() { return ""; },
        dispose() {},
      };
    },
  };
  h.drag(target);
  h.release();
  assert.deepEqual(h.opens, []);
  assert.deepEqual(h.requests, []);
  assert.deepEqual(h.layouts, []);
  assert.equal(drops.length, 1);
  const [drop] = drops;
  assert.ok(drop);
  assert.equal(drop.item.getAttribute("data-rid"), "lead-a");
  assert.deepEqual({ ...drop.request.source }, { kind: "top", rid: "lead-a", label: "Lead A" });
  assert.deepEqual({ ...drop.request.op }, { op: "move", rid: "lead-a", after: "lead-b" });
  assert.equal(drop.request.label, "Lead A");
  assert.equal(drop.request.label, drop.request.source.label);
  assert.equal(drop.request.destination, "row");
  assert.equal(drop.request.destinationPath, "");
});


test("dropping on the source's own workspace or worktree stays on the layout path", () => {
  const h = harness();
  h.drag(h.src.add("wsbar"));
  h.release();
  assert.deepEqual(h.opens, []);
  assert.deepEqual(h.requests, []);
  assert.deepEqual(h.layouts, []);

  const ownGroup = h.src.querySelector(".rwt");
  assert.ok(ownGroup);
  h.drag(ownGroup.add("wthd"));
  h.release();
  assert.deepEqual(h.opens, []);
  assert.deepEqual(h.requests, []);
});

test("a plain-folder source drops onto a repo worktree with its explicit worktree target", () => {
  const h = harness("lead", { plain: true });
  const group = h.dest.add("rwt", { "data-g": "/beta/feature", "data-admission": "admitted" });
  h.drag(group.add("wthd"));
  h.release();
  h.checkOpen("move", "/beta", "/beta/feature");
});

test("a plain-folder source drops onto another plain folder without a worktree", () => {
  const h = harness("lead", { plain: true });
  h.drag(h.dest.add("wsbar"));
  h.release();
  h.checkOpen("move", "/beta", "");
});

test("an explicitly admitted worktree takes a drop to its exact path", () => {
  const h = harness();
  const group = h.dest.add("rwt", { "data-g": "/beta/admitted", "data-admission": "admitted" });
  h.drag(group.add("wthd"));
  h.release();
  h.checkOpen("move", "/beta", "/beta/admitted");
});
