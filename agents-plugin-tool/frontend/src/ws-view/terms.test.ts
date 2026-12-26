import assert from "node:assert/strict";
import { test } from "node:test";
import { createTermController, HOVER_OPEN_MS, HOVER_CLOSE_MS, TERM_NARROW_PX } from "./terms.ts";
import { ensureZoomOverlay, openZoomPreview, isZoomOverlayOpen, closeZoomOverlay } from "./zoom.ts";
import type { TermChipElement, WsViewGlobal } from "./types.ts";
import { TestDocument, TestElement } from "./test-dom.ts";

function fixture(width = 800) {
  const doc = new TestDocument();
  const view = doc.body.appendChild(doc.createElement("div"));
  view.clientWidth = width;
  const cleanups: Array<() => void> = [];
  const hydrated: Element[] = [];
  const timers = new Map<number, { at: number; fn: () => void }>();
  const frames: FrameRequestCallback[] = [];
  let seq = 0, now = 0;
  const g = {
    innerHeight: 600,
    setTimeout(fn: () => void, ms: number) { const id = ++seq; timers.set(id, { at: now + ms, fn }); return id; },
    clearTimeout(id: number) { timers.delete(id); },
    requestAnimationFrame(fn: FrameRequestCallback) { frames.push(fn); return frames.length; }
  } as unknown as WsViewGlobal;
  const controller = createTermController({
    doc: doc.doc, global: g, viewEl: view.dom, cleanups,
    hydrateViewMath(el) { if (el) hydrated.push(el); }
  });
  function chip(title: string, parent = view): TestElement {
    const chip = parent.appendChild(new TestElement("button", doc, { class: "wsv-term-chip" }));
    const body = doc.createElement("div");
    body.appendChild(doc.createElement("p")).textContent = "Definition " + title;
    (chip.dom as TermChipElement).__wsvTermData = { title, tone: "blue", tag: "", formula: "", bodyTemplate: body.dom };
    return chip;
  }
  const first = chip("First"), second = chip("Second");
  controller.attachTermInteractions();
  function tick(ms: number): void {
    const end = now + ms;
    while (true) {
      const next = [...timers].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
      if (!next) break;
      now = next[1].at;
      timers.delete(next[0]);
      next[1].fn();
    }
    now = end;
  }
  return {
    doc, view, g, first, second, chip, controller, cleanups, hydrated, timers, tick,
    flushFrames() { for (const fn of frames.splice(0)) fn(now); },
    pop() { return view.querySelector(".wsv-term-popover")!; },
    destroy() { for (const fn of cleanups) fn(); }
  };
}

test("term imports have no DOM effects; hover opens and closes on exact controlled timer boundaries", () => {
  const f = fixture();
  assert.equal(HOVER_OPEN_MS, 100);
  assert.equal(HOVER_CLOSE_MS, 200);
  assert.equal(TERM_NARROW_PX, 360);
  assert.equal(f.pop().hidden, true);
  f.view.emit("mouseover", { target: f.first });
  f.tick(99);
  assert.equal(f.controller.state.anchorEl, null);
  f.tick(1);
  assert.equal(f.controller.state.anchorEl, f.first.dom);
  assert.equal(f.controller.state.pinned, false);
  assert.equal(f.first.getAttribute("aria-expanded"), "true");
  assert.equal(f.pop().hidden, false);
  assert.equal(f.pop().getAttribute("data-visible"), "false");
  assert.match(f.pop().textContent, /First/);
  assert.match(f.pop().textContent, /Definition First/);
  assert.match(f.pop().textContent, /Click to pin/);
  assert.equal(f.hydrated[0], f.pop().dom);
  f.flushFrames();
  assert.equal(f.pop().getAttribute("data-visible"), "true");
  f.view.emit("mouseout", { target: f.first });
  f.tick(199);
  assert.equal(f.pop().hidden, false);
  f.tick(1);
  assert.equal(f.pop().hidden, true);
  assert.equal(f.first.getAttribute("data-open"), "false");
  assert.equal(f.first.getAttribute("data-pinned"), "false");
  assert.equal(f.first.getAttribute("aria-expanded"), "false");
  f.destroy();
});

test("hover transfer keeps popover open, reentry cancels close, and disconnected chips never open", () => {
  const f = fixture();
  f.view.emit("mouseover", { target: f.first }); f.tick(HOVER_OPEN_MS);
  f.view.emit("mouseout", { target: f.first, relatedTarget: f.pop() });
  assert.equal(f.timers.size, 0);
  f.view.emit("mouseout", { target: f.first });
  f.pop().emit("mouseenter");
  f.tick(HOVER_CLOSE_MS);
  assert.equal(f.pop().hidden, false);
  f.pop().emit("mouseleave"); f.tick(HOVER_CLOSE_MS);
  assert.equal(f.pop().hidden, true);
  f.view.emit("mouseover", { target: f.second });
  f.second.isConnected = false; f.tick(HOVER_OPEN_MS);
  assert.equal(f.controller.state.anchorEl, null);
  f.second.isConnected = true;
  f.view.emit("mouseover", { target: f.second });
  f.view.emit("mouseout", { target: f.second }); f.tick(HOVER_CLOSE_MS);
  assert.equal(f.controller.state.anchorEl, null, "mouseout cancels pending hover open");
  f.destroy();
});

test("click pins, hover cannot replace a pinned chip, click toggles and Escape/outside/close dismiss", () => {
  const f = fixture();
  const click = f.view.emit("click", { target: f.first });
  assert.equal(click.stopped, true);
  assert.equal(f.controller.state.pinned, true);
  assert.equal(f.first.getAttribute("data-pinned"), "true");
  assert.match(f.pop().textContent, /Pinned/);
  assert.match(f.pop().textContent, /press Esc/);
  f.view.emit("mouseout", { target: f.first });
  f.view.emit("mouseover", { target: f.second }); f.tick(1000);
  assert.equal(f.controller.state.anchorEl, f.first.dom);
  f.view.emit("click", { target: f.first });
  assert.equal(f.controller.state.anchorEl, null);
  f.view.emit("mouseover", { target: f.first }); f.tick(HOVER_OPEN_MS);
  f.view.emit("click", { target: f.first });
  assert.equal(f.controller.state.pinned, true, "click on hover card pins it");
  f.view.emit("click", { target: f.second });
  assert.equal(f.controller.state.anchorEl, f.second.dom);
  assert.equal(f.first.getAttribute("data-open"), "false");
  const escape = f.doc.emit("keydown", { key: "Escape" });
  assert.equal(escape.defaultPrevented, true);
  assert.equal(f.controller.state.anchorEl, null);
  f.view.emit("click", { target: f.first });
  f.doc.emit("click", { target: f.pop().querySelector(".wsv-term-pop-title") });
  assert.equal(f.controller.state.anchorEl, f.first.dom);
  const close = f.pop().querySelector("[data-term-close]")!;
  f.pop().emit("click", { target: close });
  assert.equal(f.controller.state.anchorEl, null);
  f.view.emit("click", { target: f.first });
  f.doc.emit("click", { target: f.doc.body });
  assert.equal(f.controller.state.anchorEl, null);
  f.destroy();
});

test("narrow cards skip hover, pin inline at list/paragraph/block hosts and close on second click", () => {
  for (const host of ["li", "p", "div"]) {
    const f = fixture(TERM_NARROW_PX);
    const parent = f.view.appendChild(f.doc.createElement(host));
    const chip = f.chip("Inline", parent);
    f.view.emit("mouseover", { target: chip }); f.tick(1000);
    assert.equal(f.controller.state.anchorEl, null);
    f.view.emit("click", { target: chip });
    const inline = f.view.querySelector(".wsv-term-inline-card")!;
    assert.ok(inline);
    assert.equal(inline.getAttribute("role"), "region");
    assert.equal(inline.getAttribute("aria-label"), "Inline");
    assert.equal(f.pop().hidden, true);
    assert.equal(f.controller.state.pinned, true);
    assert.equal(inline.parentNode, host === "p" ? f.view : parent);
    if (host === "p") assert.equal(parent.nextSibling, inline);
    assert.doesNotMatch(inline.textContent, /Click to pin|press Esc/);
    assert.equal(f.hydrated.at(-1), inline.dom);
    f.view.emit("click", { target: chip });
    assert.equal(f.view.querySelector(".wsv-term-inline-card"), null);
    f.destroy();
  }
});

test("term cards clone precompiled definitions, arrange mini SVG, formula and tag, preserving source", () => {
  const f = fixture();
  const data = (f.first.dom as TermChipElement).__wsvTermData!;
  data.tag = "Tag";
  data.formula = "x^2";
  const template = data.bodyTemplate as unknown as TestElement;
  const paragraph = template.appendChild(f.doc.createElement("p"));
  paragraph.appendChild(f.doc.createElement("svg"));
  f.view.emit("click", { target: f.first });
  assert.ok(f.pop().querySelector(".wsv-term-pop-grid"));
  assert.ok(f.pop().querySelector(".wsv-term-mini-svg")!.querySelector("svg"));
  assert.equal(f.pop().querySelector(".wsv-term-pop-tag")!.textContent, "Tag");
  assert.equal(f.pop().querySelector("[data-ws-math]")!.textContent, "x^2");
  assert.ok(template.querySelector("svg"), "precompiled source remains intact for reopening");
  f.controller.openTermForChip(f.doc.createElement("button").dom, false);
  assert.equal(f.controller.state.anchorEl, f.first.dom, "chips without definitions are ignored");
  f.destroy();
});

test("desktop positioning clamps to host edges and flips above chips near viewport bottom", () => {
  const f = fixture(800);
  f.view.rect = { left: 100, top: 100, right: 900, bottom: 600, width: 800, height: 500 };
  f.first.rect = { left: 880, top: 520, right: 900, bottom: 550, width: 20, height: 30 };
  f.view.emit("click", { target: f.first });
  assert.equal(f.pop().style.width, "370px");
  assert.equal(f.pop().style.left, "426px");
  assert.equal(f.pop().style.top, "294px");
  f.destroy();
});

test("ResizeObserver closes across narrow boundaries, repositions desktop and disconnects on cleanup", (t) => {
  let resize!: () => void;
  let disconnected = 0;
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, "ResizeObserver");
  Object.defineProperty(globalThis, "ResizeObserver", { configurable: true, value: class {
    constructor(callback: () => void) { resize = callback; }
    observe() {}
    disconnect() { disconnected++; }
  } });
  t.after(() => {
    if (descriptor) Object.defineProperty(globalThis, "ResizeObserver", descriptor);
    else Reflect.deleteProperty(globalThis, "ResizeObserver");
  });
  const f = fixture();
  f.view.emit("click", { target: f.first });
  resize();
  assert.equal(f.controller.state.anchorEl, f.first.dom);
  f.view.clientWidth = 300; resize();
  assert.equal(f.controller.state.anchorEl, null);
  f.view.emit("click", { target: f.first });
  assert.ok(f.view.querySelector(".wsv-term-inline-card"));
  f.destroy();
  assert.equal(disconnected, 1);
  assert.equal(f.doc.listeners.get("click")!.size, 0);
  assert.equal(f.doc.listeners.get("keydown")!.size, 0);
  assert.equal(f.view.querySelector(".wsv-term-inline-card"), null);
});

test("cleanup cancels pending hover and a late animation frame cannot reopen a closed popover", () => {
  const f = fixture();
  f.view.emit("mouseover", { target: f.first });
  f.destroy(); f.tick(1000);
  assert.equal(f.controller.state.anchorEl, null);
  assert.equal(f.timers.size, 0);
  const other = fixture();
  other.view.emit("click", { target: other.first });
  other.controller.closeTermPopover(); other.flushFrames();
  assert.equal(other.pop().hidden, true);
  assert.equal(other.pop().getAttribute("data-visible"), "false");
  other.destroy();
});

test("zoom overlay initializes lazily and retains cloning, zoom limits, reset and Escape behavior", () => {
  const doc = new TestDocument();
  assert.equal(isZoomOverlayOpen(), false);
  const state = ensureZoomOverlay(doc.doc);
  assert.equal(ensureZoomOverlay(doc.doc), state);
  const world = doc.createElement("div");
  world.style.transform = "translate(1px, 2px)";
  world.appendChild(doc.createElement("svg"));
  openZoomPreview(world.dom, 300.4, 200.6, "Diagram");
  assert.equal(isZoomOverlayOpen(), true);
  const overlay = doc.body.querySelector(".wsv-zoom-overlay")!;
  const scaler = overlay.querySelector(".wsv-zoom-scaler")!;
  assert.equal(scaler.children[0]!.style.width, "300px");
  assert.equal(scaler.children[0]!.style.height, "201px");
  assert.equal(scaler.children[0]!.style.transform, "none");
  assert.equal(scaler.children[0]!.style.pointerEvents, "none");
  assert.equal(world.style.transform, "translate(1px, 2px)");
  assert.equal(overlay.querySelector(".wsv-zoom-title")!.textContent, "Diagram");
  assert.equal(state.scale, 1);
  for (let i = 0; i < 20; i++) overlay.emit("click", { target: overlay.querySelector('[data-zoom="in"]') });
  assert.equal(state.scale, 2.4);
  for (let i = 0; i < 20; i++) overlay.emit("click", { target: overlay.querySelector('[data-zoom="out"]') });
  assert.equal(state.scale, .5);
  overlay.emit("click", { target: overlay.querySelector('[data-zoom="reset"]') });
  assert.equal(state.scale, 1);
  assert.equal(doc.emit("keydown", { key: "Escape" }).defaultPrevented, true);
  assert.equal(isZoomOverlayOpen(), false);
  assert.equal(scaler.children.length, 0);
  assert.equal(doc.emit("keydown", { key: "Escape" }).defaultPrevented, false);
  openZoomPreview(world.dom, 300, 200);
  overlay.emit("click", { target: overlay.querySelector('[data-zoom="close"]') });
  assert.equal(isZoomOverlayOpen(), false);
  openZoomPreview(world.dom, 300, 200);
  overlay.emit("click");
  assert.equal(isZoomOverlayOpen(), false);
  closeZoomOverlay();
});
