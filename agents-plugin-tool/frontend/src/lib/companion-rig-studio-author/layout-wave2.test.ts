import test from "node:test";
import assert from "node:assert/strict";
import { mountStudioLayout, readLayout, STUDIO_LAYOUT_KEY, validateLayout } from "./layout.ts";
import { fixture } from "./workspace-fixture.test.ts";

const legacy = { version: 1, chatWidth: 344, chatCollapsed: false, inspectorOpen: false,
  drawerExpanded: false, activeTab: "timeline", explorerOpen: false, pipVisible: true,
  pipCollapsed: false, grid: false, jointDots: false, background: "mid-gray" };

test("old layouts receive Wave2 defaults, new fields validate without storing onion ON", () => {
  const defaults = validateLayout(legacy, 1400)!;
  assert.equal(defaults.laneScope, "all"); assert.equal(defaults.compact, false); assert.equal(defaults.snapFps, 0);
  assert.equal(defaults.onionCount, 1); assert.equal(defaults.onionStride, 6);
  for (const [field, bad] of [["laneScope", "visible"], ["compact", "true"], ["snapFps", 24],
    ["snapFps", "30"], ["onionCount", 3], ["onionStride", 2]]) {
    assert.equal(validateLayout({ ...legacy, [field as string]: bad }, 1400), undefined);
  }
  for (const snapFps of [0, 30, 60]) for (const onionCount of [1, 2]) for (const onionStride of [1, 3, 6]) {
    const result = validateLayout({ ...legacy, laneScope: "active", compact: true, snapFps, onionCount, onionStride, onionOn: true }, 1400)!;
    assert.equal(result.snapFps, snapFps); assert.equal(result.onionCount, onionCount); assert.equal(result.onionStride, onionStride);
    assert.equal("onionOn" in result, false);
  }
});

for (const old of [true, false]) test("mounted layout restores and persists Wave2 controls; legacy=" + old, async () => {
  const f = await fixture(), before = JSON.stringify(f.get().clip), selection = f.workspace.getSelection!();
  const storage = new Map<string, string>();
  storage.set(STUDIO_LAYOUT_KEY, JSON.stringify(old ? legacy : { ...legacy, laneScope: "active", compact: true,
    snapFps: 60, onionCount: 2, onionStride: 3 }));
  const localStorage = { getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => { storage.set(k, v); } };
  const view = Object.assign(new EventTarget(), { innerWidth: 1400, location: { href: "http://studio.test/companion/studio" }, localStorage });
  const base = document;
  for (const el of new Set([...f.nodes.values()].flatMap(n => [n, ...n.querySelectorAll("*")]))) {
    Object.assign(el, { click() { el.listeners.get("click")?.({ target: el, preventDefault() {}, stopPropagation() {} }); } });
  }
  const app = base.getElementById("studioApp")!;
  Object.assign(app.style, { getPropertyValue: () => "344" });
  const doc = { defaultView: view, getElementById: base.getElementById, querySelector: () => null } as unknown as Document;
  mountStudioLayout(doc);
  assert.equal(base.getElementById("btnLaneScope")!.getAttribute("aria-pressed"), String(!old));
  assert.equal(base.getElementById("btnCompact")!.getAttribute("aria-pressed"), String(!old));
  assert.equal(base.getElementById("w2Snap")!.dataset.fps, old ? "0" : "60");
  assert.equal(base.getElementById("studioDrawer")!.dataset.onionCount, old ? "1" : "2");
  assert.equal(base.getElementById("studioDrawer")!.dataset.onionStride, old ? "6" : "3");
  base.getElementById("btnCompact")!.click(); base.getElementById("btnLaneScope")!.click(); base.getElementById("w2Snap30")!.click();
  base.getElementById("studioDrawer")!.dataset.onionStride = "1";
  view.dispatchEvent(new Event("pagehide"));
  const saved = readLayout(() => localStorage, 1400)!;
  assert.equal(saved.compact, old); assert.equal(saved.laneScope, old ? "active" : "all"); assert.equal(saved.snapFps, 30);
  assert.equal(saved.onionStride, 1); assert.equal("onionOn" in saved, false);
  assert.equal(JSON.stringify(f.get().clip), before); assert.equal(f.get().dirty, false);
  assert.equal(f.workspace.getSelection!(), selection);
});
