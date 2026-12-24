import assert from "node:assert/strict";
import { test } from "node:test";
import { createRequire } from "node:module";
import { runInNewContext } from "node:vm";
import { mountViewportShortcuts } from "./viewport-shortcuts.ts";
import { createSelectionController } from "./selection-controller.ts";
import type { StudioBridge } from "./bridge.ts";

const { readAssetSource } = createRequire(import.meta.url)(
  "../../../../internal/wsdashboard/testdata/asset-source.cjs",
) as { readAssetSource(pkg: string, name: string): string };

function fixture() {
  let handler: (event: KeyboardEvent) => void = () => {};
  let previous = 0, next = 0, poses = 0, focused = false, helpers = true, axes = false;
  const views: unknown[] = [], seeks: number[] = [], toasts: string[] = [];
  const controller = createSelectionController(); controller.selectBone("head");
  const draft = { dirty: true };
  const state = { playTime: 1, v2Total: 1, drawerMode: "timeline-v2", draft };
  const S = { state, getSelectedItem: () => ({ v2Asset: { duration: 2 } }), showToast: (text: string) => toasts.push(text), stage: {
    isTransformAxesVisible: () => axes, setTransformAxesVisible: (value: boolean) => { axes = value; },
    focusSelection: () => focused,
    setCameraView: (view: unknown) => views.push(view),
    isHelpersVisible: () => helpers, setHelpersVisible: (value: boolean) => { helpers = value; },
    selectAuthorBone() {},
  } } as unknown as StudioBridge;
  const doc = { addEventListener: (_: string, fn: typeof handler) => { handler = fn; },
    removeEventListener() {}, getElementById: () => null, querySelectorAll: () => [] } as unknown as Document;
  mountViewportShortcuts(S, controller, { seek: at => seeks.push(at), previous: () => previous++, next: () => next++, pose: () => poses++ }, doc);
  const fire = (code: string, extras = {}) => {
    let prevented = false;
    handler({ code, preventDefault() { prevented = true; }, ...extras } as KeyboardEvent);
    return prevented;
  };
  return { fire, state, draft, controller, views, seeks, focus: () => { focused = true; },
    counts: () => ({ previous, next, poses, helpers, axes }), toasts };
}

test("physical comma/period seek one frame, clamp, and delegate keyframe navigation", () => {
  const f = fixture();
  f.fire("Comma"); f.fire("Period");
  f.state.playTime = 0; f.fire("Comma"); f.state.playTime = 2; f.fire("Period");
  assert.deepEqual(f.seeks, [1 - 1 / 30, 1 + 1 / 30, 0, 2]);
  f.fire("Comma", { shiftKey: true }); f.fire("Period", { shiftKey: true });
  assert.equal(f.counts().previous, 1); assert.equal(f.counts().next, 1);
});

test("focus falls back to full preset; helpers preserve selection", () => {
  const f = fixture(), selection = f.controller.get();
  f.fire("KeyF"); assert.equal((f.views[0] as { preset: string }).preset, "full");
  f.focus(); f.fire("KeyF"); assert.equal(f.views.length, 1);
  f.fire("KeyH"); assert.equal(f.counts().helpers, false);
  f.fire("KeyH"); assert.equal(f.counts().helpers, true);
  assert.equal(f.controller.get(), selection);
});

test("T toggles the translate axes that direct drag replaces and announces the state", () => {
  const f = fixture(), selection = f.controller.get();
  assert.equal(f.fire("KeyT"), true); assert.equal(f.counts().axes, true);
  assert.equal(f.fire("KeyT"), true); assert.equal(f.counts().axes, false);
  assert.deepEqual(f.toasts, ["js.companion.rig_studio.direct.axes_shown", "js.companion.rig_studio.direct.axes_hidden"]);
  assert.equal(f.fire("KeyT", { ctrlKey: true }), false);
  assert.equal(f.counts().axes, false);
  assert.equal(f.controller.get(), selection);
});

test("Escape respects overlays and typing; deselection preserves draft and drawer", () => {
  const f = fixture();
  assert.equal(f.fire("Escape", { defaultPrevented: true }), false);
  const selection = f.controller.get();
  for (const code of ["Comma", "Period", "KeyF", "KeyH", "KeyT", "Escape"]) {
    assert.equal(f.fire(code, { target: { closest: () => ({ tagName: "INPUT" }) } }), false);
  }
  assert.equal(f.controller.get(), selection);
  assert.equal(f.fire("Escape"), true);
  assert.equal(f.controller.get().kind, "none"); assert.equal(f.controller.get().explicitNone, true);
  assert.equal(f.counts().poses, 1); assert.equal(f.state.draft, f.draft);
  assert.equal(f.state.drawerMode, "timeline-v2");
  assert.equal(f.fire("Escape"), false);
});

test("classic Space playback ignores repeated keydown", () => {
  const source = readAssetSource("wsdashboard", "dashboard-companion-rig-studio.js");
  const start = source.indexOf('  document.addEventListener?.("keydown", ev => {');
  const end = source.indexOf('\n  window.WsRigStudio =', start);
  assert.ok(start >= 0 && end > start);
  let handler: (event: unknown) => void = () => {}, plays = 0;
  runInNewContext(source.slice(start, end), {
    document: { addEventListener: (_: string, fn: typeof handler) => { handler = fn; }, querySelector: () => null },
    state: { drawerMode: "timeline-v2" }, ui: { btnPlay: { click: () => plays++ } },
  });
  const event = { key: " ", preventDefault() {} };
  handler(event); handler({ ...event, repeat: true }); handler({ ...event, repeat: true });
  assert.equal(plays, 1);
  handler(event); assert.equal(plays, 2);
});
