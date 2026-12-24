import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { createContext, runInContext } from "node:vm";
import type { DockMenuItem } from "./lib/global-docking-contract.ts";
import { TestDocument, TestElement } from "./ws-view/test-dom.ts";
import type { TestEvent } from "./ws-view/test-dom.ts";

// Runs the gallery's own menu code. Only the DOM, the clock and the catalog
// around it are stand-ins.

const asset = (name: string): string => readFileSync(new URL("../../internal/wsdashboard/assets/" + name + ".js", import.meta.url), "utf8").replaceAll("\r\n", "\n");
function slice(source: string, from: string, to: string): string {
  const start = source.indexOf(from), end = source.indexOf(to, start);
  assert.ok(start >= 0 && end > start, "asset slice " + from.trim());
  return source.slice(start, end);
}
const unit = asset("cards-unit"), galleryGlobal = asset("cards-gallery-global") + asset("cards-gallery-global-panels"), hold = asset("hold-confirm");
const menuCode = [
  slice(unit, "  var lmenuEl = null", "  // --- a card ---"),
  slice(galleryGlobal, "  function dockingAllowed(", "  function visibleGlobalId("),
  "var bridge = {" + slice(galleryGlobal, "    menuChanged: function", "  });\n\n  // --- global panel DOM shell") + "};",
  slice(galleryGlobal, "  function buildGlobalCardShell(", "  function renderUnavailableGlobal("),
  slice(galleryGlobal, "  function cardMenuItems(", "  // --- mount / unmount hooks"),
].join("\n");

class Element extends TestElement {
  disabled = false; type = ""; title = "";
  override get classList() {
    const names = (): string[] => this.className.split(/\s+/).filter(Boolean), put = (list: string[]): void => { this.className = [...new Set(list)].join(" "); };
    return {
      contains: (name: string) => names().includes(name), remove: (...gone: string[]) => put(names().filter(n => !gone.includes(n))),
      add: (...more: string[]) => put([...names(), ...more]), toggle: (name: string, on: boolean) => put(on ? [...names(), name] : names().filter(n => n !== name)),
    };
  }
  focus(): void { (this.ownerDocument as Page).activeElement = this; }
}
class Page extends TestDocument {
  activeElement: TestElement | null = null;
  override createElement(tag: string): Element { const e = new Element(tag, this); e.style.setProperty = (() => {}) as unknown as string; return e; }
}

interface Options { writable?: boolean; holds?: boolean; items?: () => DockMenuItem[] }
function fixture({ writable = true, holds = true, items = () => [] }: Options = {}) {
  const doc = new Page(), page = new Element("window", doc), timers = new Map<number, () => void>(), removed: string[] = []; let timer = 0;
  const state = { items, docked: true }, panel = { id: "gp-1", kind: "ext-chat", data: {} };
  const make = (tag: string, cls = "", text = ""): Element => { const e = doc.createElement(tag); if (cls) e.className = cls; if (text) e.textContent = text; return e; };
  const env: Record<string, unknown> = {
    document: doc, doc, console, wsT: (key: string) => key, mk: make, ibtn: (cls: string) => make("button", "ibtn " + cls), licon: () => "", safeGlobalIcon: () => "", globalIconName: () => "", globalPanelTitle: () => "Chat", globalPanelSub: () => "",
    globalWritable: writable, globalDisposed: false, opt: {}, gal: {}, dg: null, Card: class { actions(): void {} },
    globalDocking: { handles: () => true, menuItems: (id: string) => state.docked && id === panel.id ? state.items() : [] }, managedGlobalKind: () => true, isHostCapable: () => true, isGlobalEligible: () => true, isHistoryPage: () => false,
    globalById: () => panel, globalMounts: {}, removeGlobalPanel: (p: { id: string }) => { removed.push(p.id); },
    addEventListener: page.addEventListener.bind(page), removeEventListener: page.removeEventListener.bind(page),
    setTimeout: (run: () => void) => { timers.set(++timer, run); return timer; }, clearTimeout: (id: number) => { timers.delete(id); },
  };
  env.window = env; const context = createContext(env); if (holds) runInContext(hold, context); runInContext(menuCode, context);
  const card = (runInContext("buildGlobalCardShell", context) as (p: object) => { page: Element; card: { menuBtn: Element } })(panel); doc.body.appendChild(card.page); (env.globalMounts as Record<string, unknown>)[panel.id] = { card: card.card, panel };
  const button = card.card.menuBtn, menu = (): TestElement | null => doc.body.querySelector(".gal-card-menu"), entry = (act: string): Element => menu()!.querySelector('[data-act="' + act + '"]') as Element;
  return {
    doc, page, state, removed, button, menu, entry, set: (name: string, value: unknown) => { env[name] = value; },
    changed: (moved: boolean) => (env.bridge as { menuChanged(id: string, moved: boolean): void }).menuChanged(panel.id, moved),
    open: () => { button.emit("click"); assert.ok(menu(), "the menu opened"); }, acts: () => menu()!.children.map(n => n.getAttribute("data-act") ?? n.getAttribute("role")),
    elapse: () => { for (const [id, run] of [...timers]) { timers.delete(id); run(); } },
  };
}
const pointer = (target: TestElement): Partial<TestEvent> => ({ target, pointerId: 1, button: 0, isPrimary: true } as Partial<TestEvent>);

function viewItems(ran: string[]): DockMenuItem[] {
  const run = (act: string) => () => { ran.push(act); };
  return [{ act: "workspace:a", label: "A", checked: true, run: run("a") }, { act: "workspace:b", label: "B", checked: false, run: run("b") }, { act: "refresh", label: "Refresh", run: run("refresh") }, { act: "remove-drawer", label: "Remove", cls: "danger", hold: true, run: run("remove-drawer") }];
}

test("a read-only catalog still offers a docked view's items, from the first paint on", () => {
  const ran: string[] = [], f = fixture({ writable: false, items: () => viewItems(ran) }); assert.equal(f.button.hidden, false);
  f.open(); assert.deepEqual(f.acts(), ["workspace:a", "workspace:b", "refresh", "remove-drawer"]);
  assert.deepEqual(["workspace:a", "workspace:b", "refresh"].map(act => [f.entry(act).getAttribute("role"), f.entry(act).getAttribute("aria-checked")]), [["menuitemradio", "true"], ["menuitemradio", "false"], ["menuitem", null]]);
  f.entry("refresh").emit("click"); assert.deepEqual(ran, ["refresh"]); assert.equal(f.menu(), null); assert.equal(f.doc.activeElement, f.button, "a dialog can return focus to the button");
  assert.equal(fixture({ writable: false }).button.hidden, true, "nothing to list, nothing to press");
});

test("the gallery's own items follow the view's behind one separator", () => {
  const f = fixture({ items: () => viewItems([]) }); f.open(); assert.deepEqual(f.acts(), ["workspace:a", "workspace:b", "refresh", "remove-drawer", "separator", "remove"]);
  f.entry("remove").emit("click"); assert.deepEqual(f.removed, ["gp-1"]);
  const plain = fixture(); plain.open(); assert.deepEqual(plain.acts(), ["remove"], "a separator needs something on both sides");
  const blocked = fixture({ items: () => viewItems([]) }); blocked.set("gal", null); blocked.open(); assert.ok(!blocked.acts().includes("remove")); assert.ok(!blocked.acts().includes("separator"));
});

test("removing a drawer from the card menu takes a finished hold", () => {
  const ran: string[] = [], f = fixture({ items: () => viewItems(ran) }); f.open(); const remove = f.entry("remove-drawer"); assert.equal(remove.disabled, false); assert.ok(remove.classList.contains("danger"));
  remove.emit("click"); assert.deepEqual(ran, []); assert.ok(f.menu(), "a click leaves the menu open");
  remove.emit("pointerdown", pointer(remove)); f.page.emit("pointerup", pointer(remove)); f.elapse(); assert.deepEqual(ran, [], "released too early");
  remove.emit("pointerdown", pointer(remove)); f.elapse(); assert.deepEqual(ran, [], "not before the release"); f.page.emit("pointerup", pointer(remove)); assert.deepEqual(ran, ["remove-drawer"]); assert.equal(f.menu(), null);

  f.open(); const again = f.entry("remove-drawer"); again.emit("pointerdown", pointer(again)); f.changed(true); assert.equal(f.menu(), null); f.elapse(); f.page.emit("pointerup", pointer(again)); assert.deepEqual(ran, ["remove-drawer"], "closing the menu cancels the hold");
});

test("without the hold helper a drawer cannot be removed from the card menu", () => {
  const ran: string[] = [], f = fixture({ holds: false, items: () => viewItems(ran) }); f.open(); const remove = f.entry("remove-drawer"); assert.equal(remove.disabled, true); remove.emit("click"); assert.deepEqual(ran, []);
  f.entry("refresh").emit("click"); assert.deepEqual(ran, ["refresh"]);
});

test("the menu is read again each time it opens and goes with the view", () => {
  let label = "one"; const f = fixture({ writable: false, items: () => [{ act: "own", label, run() {} }] });
  f.open(); assert.equal(f.entry("own").textContent, "one"); f.button.emit("click"); assert.equal(f.menu(), null); label = "two"; f.open(); assert.equal(f.entry("own").textContent, "two");
  f.changed(false); assert.ok(f.menu(), "a refresh leaves an open menu alone"); f.state.docked = false; f.changed(true); assert.equal(f.menu(), null); assert.equal(f.button.hidden, true);
  f.button.emit("click"); assert.equal(f.menu(), null); f.state.docked = true; f.changed(true); assert.equal(f.button.hidden, false);
});
