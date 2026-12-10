import assert from "node:assert/strict";
import { test } from "node:test";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { mountTimelineRange } from "./timeline-range-controller.ts";
import type { TimelineRangeCapture } from "./timeline-range-controller.ts";
import { mountViewportShortcuts } from "./viewport-shortcuts.ts";
import { createSelectionController } from "./selection-controller.ts";
import type { StudioBridge } from "./bridge.ts";
import type { StudioRangeCaptureOutcome, StudioRangeCaptureRequest } from "./capture-controller.ts";

// studioText resolves through window.wsT; echo the key plus any placeholder arguments.
Object.defineProperty(globalThis, "window", { configurable: true, value: {
  wsT: (key: string, ...args: (string | number)[]) => args.length ? `${key}(${args.join(",")})` : key,
} });

const counter = { writes: 0 };

class FakeEl {
  id = "";
  className = "";
  parentNode: FakeEl | null = null;
  children: FakeEl[] = [];
  attrs = new Map<string, string>();
  #hidden = false;
  #text = "";
  readonly style: Record<string, string> = new Proxy({} as Record<string, string>, {
    set(target, key, value) { counter.writes++; target[key as string] = value; return true; },
  });
  readonly dataset: Record<string, string> = new Proxy({} as Record<string, string>, {
    set(target, key, value) { counter.writes++; target[key as string] = value; return true; },
  });
  readonly tagName: string;
  constructor(tagName: string) { this.tagName = tagName; }
  get hidden() { return this.#hidden; }
  set hidden(value: boolean) { counter.writes++; this.#hidden = value; }
  get textContent() { return this.#text; }
  set textContent(value: string) { counter.writes++; this.#text = value; }
  setAttribute(name: string, value: string) { counter.writes++; this.attrs.set(name, value); }
  getAttribute(name: string) { return this.attrs.get(name) ?? null; }
  closest() { return null; }
  #detach(node: FakeEl) {
    const parent = node.parentNode;
    if (parent) parent.children.splice(parent.children.indexOf(node), 1);
    node.parentNode = null;
  }
  insertBefore(node: FakeEl, ref: FakeEl | null) {
    counter.writes++;
    this.#detach(node);
    const at = ref ? this.children.indexOf(ref) : -1;
    this.children.splice(at < 0 ? this.children.length : at, 0, node);
    node.parentNode = this;
    return node;
  }
  append(...nodes: FakeEl[]) { for (const node of nodes) this.insertBefore(node, null); }
  replaceChildren(...nodes: FakeEl[]) {
    counter.writes++;
    for (const child of [...this.children]) this.#detach(child);
    this.append(...nodes);
  }
  remove() { counter.writes++; this.#detach(this); }
}

type Listener = (event: KeyboardEvent) => void;

function fixture(options: { classic?: boolean; wave2?: boolean } = {}) {
  const registry = new Map<string, FakeEl>();
  const make = (id: string, parent?: FakeEl) => {
    const node = new FakeEl("div"); node.id = id; registry.set(id, node);
    if (parent) parent.append(node);
    return node;
  };
  const track = make("track"), area = make("w2Area");
  if (options.classic !== false) { make("ruler", track); make("lane", track); make("playhead", track); }
  if (options.wave2 !== false) { make("w2Ruler", area); make("w2Lanes", area); make("w2Playhead", area); }
  if (options.classic === false) registry.delete("track");
  if (options.wave2 === false) registry.delete("w2Area");
  let modal = false;
  const listeners: Listener[] = [];
  const doc = {
    getElementById: (id: string) => registry.get(id) ?? null,
    createElement: (tag: string) => new FakeEl(tag),
    querySelectorAll: () => modal ? [{ closest: () => null, getAttribute: () => null }] : [],
    addEventListener: (_: string, fn: Listener) => { listeners.push(fn); },
    removeEventListener: (_: string, fn: Listener) => { const i = listeners.indexOf(fn); if (i >= 0) listeners.splice(i, 1); },
  } as unknown as Document;
  const toasts: string[] = [];
  const state = { packInfo: { id: "pack" } as { id: string } | null, selectedKey: "clip", playTime: 0, v2Total: 0, drawerMode: "timeline-v2" };
  const S = {
    state, showToast: (text: string) => toasts.push(text),
    getSelectedItem: () => ({ v2Asset: { duration: 2 } }),
    stage: { selectAuthorBone() {} }, author: { clearPreviewCue() {} }, evaluateCurrentPose() {},
  } as unknown as StudioBridge;
  const requests: StudioRangeCaptureRequest[] = [];
  let resolve: (outcome: StudioRangeCaptureOutcome) => void = () => {};
  let drop = false;
  const capture: TimelineRangeCapture = {
    range(request) {
      requests.push(request);
      if (drop) return undefined;
      return new Promise<StudioRangeCaptureOutcome>(done => { resolve = done; });
    },
  };
  const controller = mountTimelineRange(S, capture, doc);
  const fire = (code: string, extras: Record<string, unknown> = {}) => {
    const event = {
      code, defaultPrevented: false, target: { closest: () => null },
      preventDefault() { event.defaultPrevented = true; }, ...extras,
    };
    for (const listener of [...listeners]) listener(event as unknown as KeyboardEvent);
    return event.defaultPrevented;
  };
  const at = (time: number) => { state.playTime = time; controller.sync(2); };
  const overlay = (host: FakeEl) => host.children.find(child => child.className === "rsa-range");
  const part = (host: FakeEl, cls: string, pin?: string) => overlay(host)!.children.find(child =>
    child.className === cls && (pin === undefined || child.dataset.pin === pin))!;
  return {
    S, state, doc, toasts, requests, controller, fire, at, track, area, overlay, part, listeners,
    finish: (outcome: StudioRangeCaptureOutcome) => resolve(outcome),
    setModal: (open: boolean) => { modal = open; },
    dropCaptures: () => { drop = true; },
  };
}

/** Lets the settled capture promise's continuation run. */
const settled = () => new Promise<void>(done => setImmediate(done));

test("S marks a start, closes a range, and restarts after a confirmed range", () => {
  const f = fixture();
  f.at(0.5);
  assert.equal(f.fire("KeyS"), true);
  assert.deepEqual(f.controller.get(), { kind: "start-marked", scope: "pack\u0000clip", startSec: 0.5 });
  f.at(1.5); f.fire("KeyS");
  assert.deepEqual(f.controller.get(), { kind: "range-confirmed", scope: "pack\u0000clip", startSec: 0.5, endSec: 1.5 });
  f.at(1.8); f.fire("KeyS");
  assert.deepEqual(f.controller.get(), { kind: "start-marked", scope: "pack\u0000clip", startSec: 1.8 });
  assert.deepEqual(f.toasts, []);
});

test("reverse-order marks normalize and the mark clamps to the clip duration", () => {
  const f = fixture();
  f.at(1.5); f.fire("KeyS"); f.at(0.25); f.fire("KeyS");
  assert.deepEqual(f.controller.get(), { kind: "range-confirmed", scope: "pack\u0000clip", startSec: 0.25, endSec: 1.5 });
  f.fire("Escape");
  f.state.playTime = 9; f.fire("KeyS");
  assert.equal((f.controller.get() as { startSec: number }).startSec, 2);
});

test("a zero-width second mark toasts the hint and keeps the start", () => {
  const f = fixture();
  f.at(1); f.fire("KeyS"); f.fire("KeyS");
  assert.deepEqual(f.controller.get(), { kind: "start-marked", scope: "pack\u0000clip", startSec: 1 });
  assert.deepEqual(f.toasts, ["js.companion.rig_studio.range.zero_width"]);
});

test("S without a selected clip is not consumed", () => {
  const f = fixture();
  f.state.selectedKey = "";
  assert.equal(f.fire("KeyS"), false);
  assert.equal(f.controller.get().kind, "idle");
});

test("Escape clears a range and is consumed only when the range is not idle", () => {
  const f = fixture();
  assert.equal(f.fire("Escape"), false);
  f.at(0.5); f.fire("KeyS");
  assert.equal(f.fire("Escape"), true);
  assert.equal(f.controller.get().kind, "idle");
  assert.equal(f.fire("Escape"), false);
});

test("Escape precedence: the range clears first, the viewport selection on the next press", () => {
  const f = fixture();
  const selection = createSelectionController(); selection.selectBone("head");
  let poses = 0;
  mountViewportShortcuts(f.S, selection, { seek() {}, previous() {}, next() {}, pose: () => poses++ }, f.doc);
  f.at(0.5); f.fire("KeyS"); f.at(1); f.fire("KeyS");
  assert.equal(f.fire("Escape"), true);
  assert.equal(f.controller.get().kind, "idle");
  assert.equal(selection.get().kind, "bone");
  assert.equal(poses, 0);
  assert.equal(f.fire("Escape"), true);
  assert.equal(selection.get().kind, "none");
  assert.equal(poses, 1);
});

test("clip and pack switches observed through sync reset the range", () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS");
  f.state.selectedKey = "other"; f.controller.sync(2);
  assert.equal(f.controller.get().kind, "idle");
  assert.equal(f.overlay(f.track)!.hidden, true);
  f.at(0.5); f.fire("KeyS"); f.at(1); f.fire("KeyS");
  f.state.packInfo = { id: "pack-2" }; f.controller.sync(2);
  assert.equal(f.controller.get().kind, "idle");
  assert.equal(f.overlay(f.area)!.hidden, true);
});

test("modifiers, shift, editable focus, open modals, composition and repeats are ignored", () => {
  const f = fixture();
  f.at(0.5);
  for (const extras of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }, { shiftKey: true }, { repeat: true },
    { isComposing: true }, { defaultPrevented: true }, { target: { closest: () => ({ tagName: "INPUT" }) } }]) {
    assert.equal(f.fire("KeyS", extras), extras.defaultPrevented === true, JSON.stringify(extras));
    assert.equal(f.controller.get().kind, "idle", JSON.stringify(extras));
  }
  f.setModal(true);
  assert.equal(f.fire("KeyS"), false);
  assert.equal(f.controller.get().kind, "idle");
  f.setModal(false);
  f.fire("KeyS"); f.at(1); f.fire("KeyS");
  f.setModal(true);
  assert.equal(f.fire("Escape"), false);
  assert.equal(f.fire("Digit3"), false);
  assert.equal(f.controller.get().kind, "range-confirmed");
  assert.equal(f.requests.length, 0);
});

test("digits are no-ops without a confirmed range", () => {
  const f = fixture();
  assert.equal(f.fire("Digit3"), false);
  f.at(0.5); f.fire("KeyS");
  assert.equal(f.fire("Digit3"), false);
  assert.equal(f.requests.length, 0);
  assert.deepEqual(f.toasts, []);
});

test("a digit requests one clamped range capture and toasts the staged mention", async () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS"); f.at(1.8); f.fire("KeyS");
  f.state.playTime = 1; f.controller.sync(1);
  assert.equal(f.fire("Digit3"), true);
  assert.deepEqual(f.requests, [{ startSec: 0.5, endSec: 1, splits: 3, mention: "[t 0.50s~1.00s (3분할)]" }]);
  assert.deepEqual(f.toasts, ["js.companion.rig_studio.range.capture_started(3)"]);
  assert.equal(f.overlay(f.track)!.dataset.busy, "true");
  assert.equal(f.part(f.track, "rsa-range-hint").textContent, "js.companion.rig_studio.range.capturing");
  f.finish("staged"); await settled();
  assert.deepEqual(f.toasts.slice(1), ["[t 0.50s~1.00s (3분할)]"]);
  assert.equal(f.overlay(f.track)!.dataset.busy, "false");
  assert.equal(f.part(f.track, "rsa-range-hint").textContent, "js.companion.rig_studio.range.hint");
  assert.equal(f.controller.get().kind, "range-confirmed");
});

test("a second digit while pending makes no second capture call and toasts busy", async () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS"); f.at(1.5); f.fire("KeyS");
  f.fire("Digit2");
  assert.equal(f.fire("Digit5"), true);
  assert.equal(f.requests.length, 1);
  assert.deepEqual(f.toasts, ["js.companion.rig_studio.range.capture_started(2)", "js.companion.rig_studio.range.busy"]);
  f.finish("preview"); await settled();
  assert.equal(f.toasts.at(-1), "js.toast.copied([t 0.50s~1.50s (2분할)])");
  f.fire("Digit4");
  assert.equal(f.requests.length, 2);
  assert.equal(f.requests[1]!.splits, 4);
});

test("a dropped capture request toasts busy; failed and cancelled outcomes stay silent", async () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS"); f.at(1.5); f.fire("KeyS");
  f.fire("Digit2"); f.finish("failed"); await settled();
  f.fire("Digit2"); f.finish("cancelled"); await settled();
  assert.deepEqual(f.toasts, ["js.companion.rig_studio.range.capture_started(2)", "js.companion.rig_studio.range.capture_started(2)"]);
  f.dropCaptures();
  assert.equal(f.fire("Digit9"), true);
  assert.equal(f.requests.length, 3);
  assert.equal(f.toasts.at(-1), "js.companion.rig_studio.range.busy");
  assert.equal(f.overlay(f.track)!.dataset.busy, "false");
});

test("overlays attach once in #track before #lane and in #w2Area before the playhead, surviving lane rebuilds", () => {
  const f = fixture();
  f.at(0.5);
  assert.equal(f.overlay(f.track), undefined);
  f.fire("KeyS");
  assert.deepEqual(f.track.children.map(child => child.id || child.className), ["ruler", "rsa-range", "lane", "playhead"]);
  assert.deepEqual(f.area.children.map(child => child.id || child.className), ["w2Ruler", "w2Lanes", "rsa-range", "w2Playhead"]);
  const classic = f.overlay(f.track)!, wave2 = f.overlay(f.area)!;
  assert.equal(classic.getAttribute("aria-hidden"), "true");
  assert.equal(classic.dataset.surface, "classic");
  assert.equal(wave2.dataset.surface, "wave2");
  f.doc.getElementById("lane")!.replaceChildren();
  f.doc.getElementById("w2Lanes")!.replaceChildren();
  f.at(1); f.fire("KeyS"); f.at(1.2);
  assert.equal(f.overlay(f.track), classic);
  assert.equal(f.overlay(f.area), wave2);
  assert.equal(f.track.children.filter(child => child.className === "rsa-range").length, 1);
});

test("start-marked preview follows the playhead in either direction", () => {
  const f = fixture();
  f.at(1); f.fire("KeyS");
  const root = f.overlay(f.area)!, span = f.part(f.area, "rsa-range-span"), start = f.part(f.area, "rsa-range-pin", "start");
  assert.equal(root.hidden, false);
  assert.equal(root.dataset.state, "start-marked");
  assert.equal(start.style.left, "50.000%");
  assert.equal(span.style.transform, "translateX(50.000%) scaleX(0.00000)");
  f.at(1.5);
  assert.equal(span.style.transform, "translateX(50.000%) scaleX(0.25000)");
  f.at(0.5);
  assert.equal(span.style.transform, "translateX(25.000%) scaleX(0.25000)");
  assert.equal(start.style.left, "50.000%");
});

test("confirmed overlay places pins, span and hint by percent of duration", () => {
  const f = fixture();
  f.at(1.5); f.fire("KeyS"); f.at(0.5); f.fire("KeyS");
  for (const host of [f.track, f.area]) {
    const root = f.overlay(host)!;
    assert.equal(root.dataset.state, "range-confirmed");
    assert.equal(root.dataset.busy, "false");
    assert.equal(f.part(host, "rsa-range-span").style.transform, "translateX(25.000%) scaleX(0.50000)");
    assert.equal(f.part(host, "rsa-range-pin", "start").style.left, "25.000%");
    assert.equal(f.part(host, "rsa-range-pin", "end").style.left, "75.000%");
    assert.equal(f.part(host, "rsa-range-hint").style.left, "50.000%");
    assert.equal(f.part(host, "rsa-range-hint").textContent, "js.companion.rig_studio.range.hint");
  }
  f.fire("Escape");
  assert.equal(f.overlay(f.track)!.hidden, true);
  assert.equal(f.overlay(f.area)!.hidden, true);
});

test("idle and unchanged syncs perform no DOM writes", () => {
  const f = fixture();
  counter.writes = 0;
  for (let i = 0; i < 20; i++) f.at(i / 10);
  assert.equal(counter.writes, 0);
  assert.equal(f.overlay(f.track), undefined);
  f.at(0.5); f.fire("KeyS"); f.at(1); f.fire("KeyS");
  counter.writes = 0;
  for (let i = 0; i < 20; i++) f.at(i / 10);
  assert.equal(counter.writes, 0);
  f.fire("Escape");
  counter.writes = 0;
  for (let i = 0; i < 20; i++) f.at(i / 10);
  assert.equal(counter.writes, 0);
});

test("a missing wave2 surface still renders the classic overlay", () => {
  const f = fixture({ wave2: false });
  f.at(0.5); f.fire("KeyS");
  assert.equal(f.overlay(f.track)!.hidden, false);
  assert.equal(f.overlay(f.area), undefined);
});

test("the classic playhead sink forwards the clamped duration to the range overlay", () => {
  const source = readFileSync(new URL("../../../../internal/wsdashboard/assets/dashboard-companion-rig-studio-timeline.js", import.meta.url), "utf8");
  const start = source.indexOf("    function updateTimelineTimeReadout(dur) {");
  const end = source.indexOf("\n    function renderRail()", start);
  assert.ok(start >= 0 && end > start);
  const synced: number[] = [];
  runInNewContext(source.slice(start, end) + "\nupdateTimelineTimeReadout(0.05); updateTimelineTimeReadout(3); updateTimelineTimeReadout(0);", {
    S: { author: { syncTimelineRange: (d: number) => synced.push(d) } },
    state: { playTime: 1 }, ui: {}, clamp: (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v)),
    getSelectedItem: () => null, getItemDuration: () => 2,
  });
  assert.deepEqual(synced, [0.1, 3, 2]);
});

test("dispose removes the key listener and overlays", () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS");
  f.controller.dispose();
  assert.equal(f.listeners.length, 0);
  assert.equal(f.overlay(f.track), undefined);
  assert.equal(f.overlay(f.area), undefined);
  f.at(1);
  assert.equal(f.overlay(f.track), undefined);
});

test("unchanged start-marked playback frames do not rewrite span layout", () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS"); f.at(1);
  counter.writes = 0;
  for (let i = 0; i < 20; i++) f.at(1);
  assert.equal(counter.writes, 0);
  for (const host of [f.track, f.area]) {
    assert.equal(f.part(host, "rsa-range-span").style.transform, "translateX(25.000%) scaleX(0.25000)");
  }
});

test("moving start-marked frames only mutate the span transform", () => {
  const f = fixture();
  f.at(0.5); f.fire("KeyS");
  for (const time of [0.75, 1, 1.5, 0.25]) {
    counter.writes = 0;
    f.at(time);
    assert.equal(counter.writes, 2, "one transform update per surface");
    for (const host of [f.track, f.area]) {
      const span = f.part(host, "rsa-range-span");
      assert.equal(span.style.left, undefined);
      assert.equal(span.style.width, undefined);
      assert.ok(span.style.transform!.startsWith("translateX("));
    }
  }
});
