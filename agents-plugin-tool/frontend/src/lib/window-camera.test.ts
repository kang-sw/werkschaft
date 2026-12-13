import assert from "node:assert/strict";
import test from "node:test";
import { openFrozenOverlay } from "./window-camera.ts";
import type { CaptureSpec, ComposerLike } from "./window-camera.ts";
import type { FrozenDOM } from "./window-capture-contract.ts";

// A local DOM/canvas stand-in drives pointer events, crop completion, the note,
// and Apply. No browser, shared host globals, or production hooks are needed.
class ElementStub extends EventTarget {
  children: ElementStub[] = [];
  style: Record<string, string> = {};
  className = ""; textContent = ""; hidden = false;
  naturalWidth = 100; naturalHeight = 100;
  classList = { toggle() {}, remove() {} };
  attrs = new Map<string, string>();
  append(...children: ElementStub[]): void { this.children.push(...children); }
  appendChild(child: ElementStub): ElementStub { this.append(child); return child; }
  get lastChild(): ElementStub | undefined { return this.children.at(-1); }
  setAttribute(k: string, v: string): void { this.attrs.set(k, v); }
  removeAttribute(k: string): void { this.attrs.delete(k); }
  closest(): null { return null; }
  contains(child: ElementStub): boolean { return this.children.includes(child); }
  setPointerCapture(): void {}
  hasPointerCapture(): boolean { return false; }
  focus(): void {}
  remove(): void {}
  getContext() { return { drawImage() {} }; }
  toBlob(done: (blob: Blob) => void): void { queueMicrotask(() => done(new Blob(["png"], { type: "image/png" }))); }
}
function pointer(layer: ElementStub, type: string, x: number, y: number): void {
  const event = new Event(type, { cancelable: true });
  Object.assign(event, { pointerId: 1, isPrimary: true, pointerType: "mouse", button: 0, clientX: x, clientY: y });
  layer.dispatchEvent(event);
}
for (const scenario of ["hit", "partial-hit", "empty", "partial-empty", "missing"] as const) {
  test("camera Apply stores projection and conservative outcome: " + scenario, { timeout: 5000 }, async () => {
    const body = new ElementStub(), elements: ElementStub[] = [];
    const view = Object.assign(new EventTarget(), { innerWidth: 100, innerHeight: 100,
      requestAnimationFrame: () => 1, cancelAnimationFrame() {} });
    const doc = Object.assign(new EventTarget(), { defaultView: view, body, querySelector: () => null,
      createElement() { const element = new ElementStub(); elements.push(element); return element; } });
    const hit = scenario === "hit" || scenario === "partial-hit";
    const snapshot: FrozenDOM | null = scenario === "missing" ? null : {
      viewport: { width: 100, height: 100 }, partial: scenario.startsWith("partial"), truncated: false,
      nodes: hit ? [{ id: 1, parent: null, segment: "button#save", text: "Save", rank: 1,
        rect: { x: 10, y: 10, width: 20, height: 20 }, textRect: { x: 12, y: 12, width: 5, height: 5 } }] : [],
    };
    let onApply: (text: string) => void = () => { throw new Error("note not ready"); };
    let noteOpened: () => void = () => {};
    const noteReady = new Promise<void>(resolve => { noteOpened = resolve; });
    let attached: (spec: CaptureSpec) => void = () => {};
    const insertion = new Promise<CaptureSpec>(resolve => { attached = resolve; });
    const composer: ComposerLike = {
      openCaptureNote(o) { onApply = o.onApply; noteOpened(); return { close() {} }; },
      addPreviewRegionCapture(spec) { attached(spec); return { ok: true }; },
    };
    const overlay = openFrozenOverlay({ doc: doc as unknown as Document,
      frozen: { id: "capture", source: "main", label: "Main", viewport: { width: 100, height: 100 },
        png: new Blob(["png"], { type: "image/png" }), snapshot }, recipient: "Receiver", composer,
      t: key => key, toast: text => { throw new Error(text); }, onClose() {},
    });
    try {
      const layer = overlay.layer as unknown as ElementStub;
      elements[1]!.dispatchEvent(new Event("load"));
      pointer(layer, "pointerdown", 0, 0);
      pointer(layer, "pointermove", 50, 50);
      pointer(layer, "pointerup", 50, 50);
      await noteReady;
      onApply("A note");
      const spec = await insertion;
      assert.equal(spec.note, "A note");
      assert.equal(spec.lineage, null);
      assert.equal(spec.context.source, "main");
      assert.equal(spec.lineageState, hit ? "ok" : scenario === "empty" ? "empty" : "unavailable");
      if (hit) assert.deepEqual(spec.projection!.items, [{ selector: "button#save", text: "Save" }]);
      else assert.equal(spec.projection, null);
    } finally { overlay.close("test-cleanup"); }
  });
}
