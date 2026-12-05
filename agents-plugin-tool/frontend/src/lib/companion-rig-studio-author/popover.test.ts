import assert from "node:assert/strict";
import { test } from "node:test";
import { getStudioPopoverLayer, placeStudioPopover } from "./popover.ts";

type Listener = (event: any) => void;
class El {
  id = ""; className = ""; hidden = false; parentNode: El | null = null; children: El[] = [];
  dataset: Record<string, string> = {}; style: Record<string, string> = {}; attrs = new Map<string, string>();
  listeners = new Map<string, Listener>(); focused = false; rect: DOMRect | null = null; width = 0; height = 0;
  classes = new Set<string>();
  classList = { add: (c: string) => this.classes.add(c), remove: (c: string) => this.classes.delete(c), contains: (c: string) => this.classes.has(c) };
  append(node: El) { node.parentNode?.children.splice(node.parentNode.children.indexOf(node), 1); this.children.push(node); node.parentNode = this; }
  contains(node: El | null): boolean { return !!node && (node === this || this.children.some(child => child.contains(node))); }
  setAttribute(k: string, v: string) { this.attrs.set(k, v); }
  getAttribute(k: string) { return this.attrs.get(k) ?? null; }
  addEventListener(k: string, fn: Listener) { this.listeners.set(k, fn); }
  removeEventListener(k: string) { this.listeners.delete(k); }
  focus() { this.focused = true; }
  getBoundingClientRect() { return this.rect ?? ({ left: 0, top: 0, right: this.width, bottom: this.height, width: this.width, height: this.height } as DOMRect); }
  get offsetWidth() { return this.width; }
  get offsetHeight() { return this.height; }
}
const rect = (left: number, top: number, width: number, height: number) =>
  ({ left, top, width, height, right: left + width, bottom: top + height, x: left, y: top }) as DOMRect;

function fixture() {
  const app = new El(), body = new El(), docListeners = new Map<string, Listener>(), winListeners = new Map<string, Listener>();
  app.id = "studioApp"; body.append(app);
  const all = () => { const out: El[] = []; const walk = (n: El) => { out.push(n); n.children.forEach(walk); }; walk(body); return out; };
  const doc = {
    body,
    defaultView: { innerWidth: 400, innerHeight: 300, addEventListener: (k: string, fn: Listener) => winListeners.set(k, fn) },
    getElementById: (id: string) => all().find(n => n.id === id) ?? null,
    createElement: () => new El(),
    addEventListener: (k: string, fn: Listener) => docListeners.set(k, fn),
  } as unknown as Document;
  const make = (id: string, parent: El = app) => { const n = new El(); n.id = id; parent.append(n); return n; };
  return { doc, app, docListeners, winListeners, make };
}

test("placement sits below the anchor with a gap, clamps to the 8px margin and flips up without room", () => {
  const vp = { width: 400, height: 300 };
  assert.deepEqual(placeStudioPopover(rect(20, 10, 60, 28), { width: 168, height: 100 }, vp), { left: 20, top: 44, flipped: false });
  assert.equal(placeStudioPopover(rect(350, 10, 40, 28), { width: 168, height: 100 }, vp).left, 400 - 168 - 8, "clamped to the right margin");
  assert.equal(placeStudioPopover(rect(-30, 10, 40, 28), { width: 168, height: 100 }, vp).left, 8, "clamped to the left margin");
  assert.equal(placeStudioPopover(rect(300, 10, 60, 28), { width: 100, height: 50 }, vp, "end").left, 260, "end-aligned to the anchor's right edge");
  assert.deepEqual(placeStudioPopover(rect(20, 250, 60, 28), { width: 168, height: 100 }, vp), { left: 20, top: 144, flipped: true });
  assert.equal(placeStudioPopover(rect(20, 60, 60, 28), { width: 168, height: 290 }, vp).top, 8, "tall panels never leave the top margin");
});

test("layer is a per-document singleton that creates #studioPopLayer and adopts registered panels", () => {
  const f = fixture();
  const layer = getStudioPopoverLayer(f.doc);
  assert.equal(getStudioPopoverLayer(f.doc), layer);
  assert.equal((layer.root as unknown as El).id, "studioPopLayer");
  assert.equal((layer.root as unknown as El).parentNode, f.app);
  const anchor = f.make("btnViewMenu"), panel = f.make("popView");
  layer.register({ anchor: anchor as unknown as HTMLElement, panel: panel as unknown as HTMLElement });
  assert.equal(panel.parentNode, layer.root as unknown as El);
  assert.equal(panel.hidden, true); assert.equal(panel.classes.has("rs-pop"), true);
  assert.equal(anchor.getAttribute("aria-haspopup"), "dialog");
  assert.equal(anchor.getAttribute("aria-expanded"), "false");
  assert.equal(anchor.getAttribute("aria-controls"), "popView");
});

test("one popover is open at a time; outside pointerdown and Escape dismiss, Escape restores anchor focus", () => {
  const f = fixture();
  const existing = f.make("studioPopLayer");
  const layer = getStudioPopoverLayer(f.doc);
  assert.equal(layer.root as unknown as El, existing, "an existing template layer is reused");
  const a1 = f.make("a1"), p1 = f.make("p1"), a2 = f.make("a2"), p2 = f.make("p2"), outside = f.make("outside");
  p2.setAttribute("role", "menu");
  a1.rect = rect(20, 10, 60, 28); p1.width = 168; p1.height = 100;
  let opened = 0, closed = 0;
  const h1 = layer.register({ anchor: a1 as unknown as HTMLElement, panel: p1 as unknown as HTMLElement, onOpen: () => opened++, onClose: () => closed++ });
  const h2 = layer.register({ anchor: a2 as unknown as HTMLElement, panel: p2 as unknown as HTMLElement });
  assert.equal(a2.getAttribute("aria-haspopup"), "menu");

  a1.listeners.get("click")!({});
  assert.equal(h1.isOpen(), true); assert.equal(p1.hidden, false); assert.equal(opened, 1);
  assert.equal(a1.getAttribute("aria-expanded"), "true");
  assert.deepEqual([p1.style.left, p1.style.top, p1.dataset.flipped], ["20px", "44px", "false"]);

  h2.open();
  assert.equal(h1.isOpen(), false); assert.equal(p1.hidden, true); assert.equal(closed, 1); assert.equal(h2.isOpen(), true);

  f.docListeners.get("pointerdown")!({ target: p2 });
  assert.equal(h2.isOpen(), true, "pointerdown inside the panel keeps it open");
  f.docListeners.get("pointerdown")!({ target: outside });
  assert.equal(h2.isOpen(), false);

  h1.toggle(); a1.focused = false;
  let prevented = false;
  f.docListeners.get("keydown")!({ key: "Escape", preventDefault: () => { prevented = true; } });
  assert.equal(h1.isOpen(), false); assert.equal(prevented, true); assert.equal(a1.focused, true);
  prevented = false;
  f.docListeners.get("keydown")!({ key: "Escape", preventDefault: () => { prevented = true; } });
  assert.equal(prevented, false, "Escape passes through when nothing is open");

  h1.open(); a1.rect = rect(20, 250, 60, 28); f.winListeners.get("resize")!({});
  assert.deepEqual([p1.style.top, p1.dataset.flipped], ["144px", "true"], "open popovers follow viewport resize");
  layer.closeAll(); assert.equal(h1.isOpen(), false);
  h1.dispose(); assert.equal(a1.listeners.has("click"), false);
});

test("trigger:false panels bind no anchor click and open at a per-call anchor", () => {
  const f = fixture();
  const layer = getStudioPopoverLayer(f.doc);
  const more = f.make("btnDrawerMore"), meta = f.make("v2MetaPop"), row1 = f.make("row1"), row2 = f.make("row2"), clip = f.make("popClip"), outside = f.make("outside");
  more.rect = rect(300, 200, 28, 28); row1.rect = rect(10, 40, 28, 28); row2.rect = rect(10, 80, 28, 28);
  meta.width = clip.width = 160; meta.height = clip.height = 50;
  const metaHandle = layer.register({ anchor: more as unknown as HTMLElement, panel: meta as unknown as HTMLElement, align: "end", trigger: false });
  assert.equal(more.listeners.has("click"), false);
  assert.equal(more.getAttribute("aria-controls"), null, "the shared anchor keeps its own menu's ARIA");
  metaHandle.open();
  assert.equal(meta.hidden, false); assert.deepEqual([meta.style.left, meta.style.top], ["168px", "234px"]);
  const clipHandle = layer.register({ anchor: row1 as unknown as HTMLElement, panel: clip as unknown as HTMLElement, trigger: false });
  clipHandle.toggle(row2 as unknown as HTMLElement);
  assert.equal(metaHandle.isOpen(), false); assert.equal(clipHandle.isOpen(), true);
  assert.equal(clip.style.top, "114px", "placed under the clicked row");
  assert.equal(row2.getAttribute("aria-expanded"), "true");
  f.docListeners.get("pointerdown")!({ target: row2 });
  assert.equal(clipHandle.isOpen(), true, "the per-call anchor is exempt from outside dismissal");
  clipHandle.toggle(row1 as unknown as HTMLElement);
  assert.equal(clipHandle.isOpen(), true); assert.equal(clip.style.top, "74px", "another row re-anchors instead of closing");
  assert.equal(row2.getAttribute("aria-expanded"), "false");
  clipHandle.toggle(row1 as unknown as HTMLElement);
  assert.equal(clipHandle.isOpen(), false, "the same row toggles closed");
  clipHandle.open(row2 as unknown as HTMLElement); row2.focused = false;
  f.docListeners.get("keydown")!({ key: "Escape", preventDefault() {} });
  assert.equal(row2.focused, true, "Escape returns focus to the per-call anchor");
  metaHandle.open(); f.docListeners.get("pointerdown")!({ target: outside });
  assert.equal(metaHandle.isOpen(), false);
});
