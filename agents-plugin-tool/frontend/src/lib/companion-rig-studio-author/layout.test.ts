import test from "node:test";
import assert from "node:assert/strict";
import { mountStudioLayout, clampChatWidth, readLayout, saveLayout, STUDIO_LAYOUT_KEY, validateLayout } from "./layout.ts";
import type { StudioLayout } from "./layout.ts";
import { BACKDROP_ORDER, mountStudioBackdrop, resolveBackdrop, studioBackdrop } from "./backdrop.ts";

const sample: StudioLayout = { version: 1, chatWidth: 420, chatCollapsed: true,
  inspectorOpen: true, drawerExpanded: true, activeTab: "sm", explorerOpen: true,
  pipVisible: false, pipCollapsed: true, grid: false, jointDots: true, quadView: false, background: "mid-gray",
  laneScope: "all", compact: false, snapFps: 0, onionCount: 1, onionStride: 6 };
function memory() {
  const values = new Map<string, string>();
  return { getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => { values.set(key, value); } };
}
test("save and restore the complete versioned layout", () => {
  const storage = memory();
  saveLayout(() => storage, sample);
  assert.deepEqual(JSON.parse(storage.getItem(STUDIO_LAYOUT_KEY)!), sample);
  assert.deepEqual(readLayout(() => storage, 1400), sample);
});
test("widths clamp to viewport and pane bounds", () => {
  assert.equal(clampChatWidth(99999, 1400), 480);
  assert.equal(clampChatWidth(-99, 1400), 280);
  assert.equal(clampChatWidth(420, 320), 256);
  assert.equal(clampChatWidth(420, 20), 0);
  assert.equal(validateLayout({ ...sample, chatWidth: 9999 }, 400)?.chatWidth, 336);
});
test("corrupt JSON, wrong versions and invalid schema fall back", () => {
  const storage = memory();
  for (const raw of ["{", "null", "[]", JSON.stringify({ ...sample, version: 2 }),
    JSON.stringify({ ...sample, explorerOpen: "false" }), JSON.stringify({ ...sample, background: "url(evil)" }),
    JSON.stringify({ ...sample, activeTab: "unknown" }), JSON.stringify({ ...sample, chatWidth: "420" })]) {
    storage.setItem(STUDIO_LAYOUT_KEY, raw);
    assert.equal(readLayout(() => storage, 1400), undefined);
  }
  assert.equal(validateLayout({ ...sample, chatWidth: Infinity }, 1400), undefined);
});
test("disabled storage and quota failures are optional", () => {
  const denied = () => { throw new Error("disabled"); };
  assert.equal(readLayout(denied, 1200), undefined);
  assert.doesNotThrow(() => saveLayout(denied, sample));
  assert.doesNotThrow(() => saveLayout(() => ({ getItem: () => null, setItem() { throw Error("quota"); } }), sample));
});
test("every stage preset round-trips its identity and rendered colors", () => {
  for (const background of BACKDROP_ORDER) {
    const storage = memory();
    const first = studioBackdrop({} as Document);
    first.set(background);
    saveLayout(() => storage, { ...sample, background: first.id() });
    const second = studioBackdrop({} as Document);
    second.set(readLayout(() => storage, 1400)!.background);
    assert.equal(second.id(), background);
    assert.deepEqual(second.get(), resolveBackdrop(background));
    assert.equal(second.get().css, first.get().css);
  }
});

test("mounted controls restore chrome and stage swatch, then save live changes", () => {
  class ElementStub extends EventTarget {
    hidden = false;
    open = false;
    dataset: Record<string, string> = {};
    title = "";
    textContent = "";
    attrs = new Map<string, string>();
    classes = new Set<string>();
    classList = {
      contains: (name: string) => this.classes.has(name),
      toggle: (name: string) => { if (this.classes.has(name)) this.classes.delete(name); else this.classes.add(name); },
    };
    css = new Map<string, string>();
    style = { background: "", setProperty: (k: string, v: string) => { this.css.set(k, v); },
      getPropertyValue: (k: string) => this.css.get(k) ?? "" };
    getAttribute(name: string) { return this.attrs.get(name) ?? null; }
    setAttribute(name: string, value: string) { this.attrs.set(name, value); }
    click() { this.dispatchEvent(new Event("click")); }
  }
  const ids = ["studioApp", "studioDrawer", "studioExplorer", "studioChatToggle", "btnInspectorToggle",
    "btnDrawerExpand", "btnGridToggle", "btnJointDots", "btnQuadView", "btnPipVisible", "btnPipToggle", "pipCard", "vp", "btnStudioBackdrop"];
  const nodes = Object.fromEntries(ids.map(id => [id, new ElementStub()]));
  const node = (id: string) => nodes[id]!;
  const view = Object.assign(new EventTarget(), {
    innerWidth: 1200, location: { href: "https://studio.test/companion/studio" }, localStorage: memory(),
    MutationObserver: class { constructor(_callback: () => void) {} observe() {} },
  });
  const doc = { defaultView: view, getElementById: (id: string) => nodes[id] ?? null,
    querySelector: () => ({ click() { node("studioDrawer").dataset.drawerMode = "sm"; } }) } as unknown as Document;
  node("btnInspectorToggle").setAttribute("aria-expanded", "false");
  node("btnPipToggle").setAttribute("aria-expanded", "true");
  node("btnGridToggle").setAttribute("aria-checked", "true");
  node("btnJointDots").setAttribute("aria-checked", "false");
  node("btnQuadView").setAttribute("aria-pressed", "false");
  for (const [id, attr] of [["btnInspectorToggle", "aria-expanded"], ["btnPipToggle", "aria-expanded"],
    ["btnGridToggle", "aria-checked"], ["btnJointDots", "aria-checked"], ["btnQuadView", "aria-pressed"]]) {
    node(id!).addEventListener("click", () => node(id!).setAttribute(attr!, String(node(id!).getAttribute(attr!) !== "true")));
  }
  node("studioChatToggle").addEventListener("click", () => node("studioApp").classList.toggle("rsa-chat-collapsed"));
  node("btnDrawerExpand").addEventListener("click", () => node("studioDrawer").classList.toggle("rs-drawer-expanded"));
  node("btnPipVisible").addEventListener("click", () => { node("pipCard").hidden = !node("pipCard").hidden; });
  mountStudioBackdrop(doc);
  saveLayout(() => view.localStorage, sample);
  const mounted = mountStudioLayout(doc);
  mounted.restoreTab();
  assert.equal(node("studioApp").style.getPropertyValue("--chat-w"), "420px");
  assert.equal(node("studioApp").classes.has("rsa-chat-collapsed"), true);
  assert.equal(node("btnInspectorToggle").getAttribute("aria-expanded"), "true");
  assert.equal(node("studioExplorer").open, true);
  assert.equal(node("pipCard").hidden, true);
  assert.equal(node("btnPipToggle").getAttribute("aria-expanded"), "false");
  assert.equal(node("btnGridToggle").getAttribute("aria-checked"), "false");
  assert.equal(node("btnJointDots").getAttribute("aria-checked"), "true");
  assert.equal(node("vp").style.background, resolveBackdrop("mid-gray").css);
  view.dispatchEvent(new Event("pagehide"));
  assert.deepEqual(readLayout(() => view.localStorage, 1200), sample);
  node("btnStudioBackdrop").click();
  assert.equal(readLayout(() => view.localStorage, 1200)?.background, "light");
  view.innerWidth = 320;
  view.dispatchEvent(new Event("resize"));
  assert.equal(node("studioApp").style.getPropertyValue("--chat-w"), "256px");
});

for (const activeTab of ["calibration", "sm"] as const) for (const earlyChoice of [false, true]) {
  test("pending " + activeTab + " tab survives early saves; early choice=" + earlyChoice, () => {
    const storage = memory();
    saveLayout(() => storage, { ...sample, activeTab });
    const view = Object.assign(new EventTarget(), {
      innerWidth: 1200, localStorage: storage,
      location: { href: "https://studio.test/companion/studio" },
    });
    const drawer = { dataset: { drawerMode: "timeline-v2" }, classList: { contains: () => true } };
    const tabs = new EventTarget();
    const explorer = Object.assign(new EventTarget(), { open: false });
    const widths = new Map<string, string>();
    const app = { classList: { contains: () => true },
      style: { setProperty: (k: string, v: string) => { widths.set(k, v); },
        getPropertyValue: (k: string) => widths.get(k) ?? "" } };
    const chooseTab = (tab: string) => {
      drawer.dataset.drawerMode = tab === "timeline" ? "timeline-v2" : tab;
      const event = new Event("click");
      Object.defineProperty(event, "target", { value: { closest: () => ({ dataset: { drawerTab: tab } }) } });
      tabs.dispatchEvent(event);
    };
    const doc = {
      defaultView: view,
      getElementById: (id: string) => ({ studioApp: app, studioDrawer: drawer, drawerTabs: tabs,
        studioExplorer: explorer } as Record<string, unknown>)[id] ?? null,
      querySelector: (selector: string) => ({ click: () => chooseTab(selector.includes("calibration") ? "calibration" : "sm") }),
    } as unknown as Document;
    const mounted = mountStudioLayout(doc);
    // No pack completion: simulate pagehide, resizing, and an explorer toggle
    // while the model is still loading (or has failed to load).
    view.dispatchEvent(new Event("pagehide"));
    assert.equal(readLayout(() => storage, 1200)?.activeTab, activeTab);
    view.innerWidth = 320;
    view.dispatchEvent(new Event("resize"));
    explorer.open = true;
    explorer.dispatchEvent(new Event("toggle"));
    assert.equal(readLayout(() => storage, 320)?.activeTab, activeTab);
    assert.equal(readLayout(() => storage, 320)?.chatWidth, 256);
    if (earlyChoice) {
      chooseTab("timeline");
      mounted.restoreTab();
      assert.equal(drawer.dataset.drawerMode, "timeline-v2");
      assert.equal(readLayout(() => storage, 320)?.activeTab, "timeline");
      return;
    }
    mounted.restoreTab();
    assert.equal(drawer.dataset.drawerMode, activeTab);
    chooseTab("timeline");
    view.dispatchEvent(new Event("pagehide"));
    assert.equal(readLayout(() => storage, 320)?.activeTab, "timeline");
    mounted.restoreTab();
    assert.equal(drawer.dataset.drawerMode, "timeline-v2", "hydration only applies once");
  });
}

for (const [suffix, bootTab, expected] of [
  ["#tab=sm", "", "sm"],
  ["#tab=calibration", "", "calibration"],
  ["?tab=sm", "sm", "sm"],
  ["?tab=calibration#tab=sm", "calibration", "sm"],
  ["?tab=bogus", "", "timeline"],
  ["#tab=bogus", "", "timeline"],
  ["?tab=sm#tab=bogus", "sm", "timeline"],
  ["?tab=simulator", "sm", "sm"],
  ["#tab=SM", "", "sm"],
] as const) {
  test("URL tab precedence and early persistence: " + suffix, () => {
    const storage = memory();
    saveLayout(() => storage, { ...sample, activeTab: "timeline" });
    const view = Object.assign(new EventTarget(), {
      innerWidth: 1200, localStorage: storage,
      location: { href: "https://studio.test/companion/studio" + suffix },
    });
    const drawer = { dataset: { drawerMode: "timeline-v2" }, classList: { contains: () => false } };
    let savedClicks = 0;
    const doc = {
      defaultView: view,
      getElementById: (id: string) => id === "studioDrawer" ? drawer : null,
      querySelector: () => ({ click() { savedClicks++; drawer.dataset.drawerMode = "timeline-v2"; } }),
    } as unknown as Document;
    // bootTab is already normalized by the server, exactly as workspace.pack receives it.
    const mounted = mountStudioLayout(doc, bootTab);
    view.dispatchEvent(new Event("pagehide"));
    assert.equal(readLayout(() => storage, 1200)?.activeTab, expected);
    // Delayed pack applies resolveInitialTab before it calls restoreTab.
    drawer.dataset.drawerMode = expected === "timeline" ? "timeline-v2" : expected;
    mounted.restoreTab();
    assert.equal(savedClicks, expected === "timeline" ? 1 : 0);
    assert.equal(drawer.dataset.drawerMode, expected === "timeline" ? "timeline-v2" : expected);
    view.dispatchEvent(new Event("pagehide"));
    assert.equal(readLayout(() => storage, 1200)?.activeTab, expected);
  });
}

test("legacy v1 layout without quadView defaults to false, and saved quadView true restores and observes aria-pressed", () => {
  const { quadView: _omitted, ...legacy } = sample;
  assert.equal("quadView" in legacy, false);
  const storage = memory();
  storage.setItem(STUDIO_LAYOUT_KEY, JSON.stringify(legacy));
  assert.equal(readLayout(() => storage, 1400)?.quadView, false);
  assert.equal(validateLayout({ ...legacy, quadView: "true" }, 1400), undefined);

  saveLayout(() => storage, { ...sample, quadView: true });
  const attrs = new Map<string, string>([["aria-pressed", "false"]]);
  const observed: { node: unknown; filter?: string[] }[] = [];
  let notify: (() => void) | undefined;
  let clicks = 0;
  const quadBtn = {
    getAttribute: (name: string) => attrs.get(name) ?? null,
    setAttribute: (name: string, value: string) => { attrs.set(name, value); if (observed.some(o => o.node === quadBtn)) notify?.(); },
    click: () => { clicks++; quadBtn.setAttribute("aria-pressed", String(attrs.get("aria-pressed") !== "true")); },
  };
  const view = Object.assign(new EventTarget(), {
    innerWidth: 1200, localStorage: storage, location: { href: "https://studio.test/companion/studio" },
    MutationObserver: class {
      constructor(cb: () => void) { notify = cb; }
      observe(node: unknown, opts?: { attributeFilter?: string[] }) { observed.push({ node, filter: opts?.attributeFilter }); }
    },
  });
  const doc = { defaultView: view, getElementById: (id: string) => id === "btnQuadView" ? quadBtn : null, querySelector: () => null } as unknown as Document;
  mountStudioLayout(doc);
  assert.equal(clicks, 1);
  assert.equal(attrs.get("aria-pressed"), "true");
  assert.ok(observed.some(o => o.node === quadBtn && o.filter?.includes("aria-pressed")));
  quadBtn.click();
  assert.equal(readLayout(() => storage, 1200)?.quadView, false);
  quadBtn.click();
  assert.equal(readLayout(() => storage, 1200)?.quadView, true);
});
