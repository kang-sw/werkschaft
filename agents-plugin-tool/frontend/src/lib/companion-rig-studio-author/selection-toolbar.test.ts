import assert from "node:assert/strict";
import { test } from "node:test";
import { fixture, Element } from "./workspace-fixture.test.ts";
import { createSelectionController } from "./selection-controller.ts";
import { mountStudioToolbar } from "./toolbar.ts";
import { canUseStudioShortcut } from "./shortcuts.ts";

test("toolbar derives pressed, disabled and translated reasons from the controller, and pointer clicks release shortcut focus", async () => {
  const f = await fixture(), selection = createSelectionController();
  let active: Element | null = null;
  class Button extends Element {
    override title = "";
    blurs = 0;
    constructor(id: string, mode?: string) { super("button"); this.id = id; if (mode) this.dataset.xformMode = mode; }
    blur() { this.blurs++; active = null; }
  }
  const root = new Element(), move = new Button("move", "translate"), rotate = new Button("rotate", "rotate"),
    space = new Button("btnXformSpace");
  root.append(move, rotate, space);
  move.title = "Move W"; rotate.title = "Rotate E";
  const keys = new Map<string, (event: KeyboardEvent) => void>();
  const doc = {
    getElementById: (id: string) => id === "studioViewportToolbar" ? root : id === space.id ? space : null,
    querySelectorAll: (selector: string) => selector.includes("#studioViewportToolbar button") ? [move, rotate, space] : [],
    addEventListener: (name: string, handler: (event: KeyboardEvent) => void) => keys.set(name, handler),
  } as unknown as Document;
  Object.assign(window, { wsT: (key: string) => "translated:" + key });
  const changed: unknown[] = [];
  const toolbar = mountStudioToolbar(f.S, { selection, transform: (...args) => changed.push(args) }, doc)!;
  selection.selectBone("head");
  const reason = "js.companion.rig_studio.strip.reason.fk_rotate_only";
  selection.setCapability({ translate: false, rotate: true, translateReason: reason });
  assert.equal(move.disabled, true); assert.equal(rotate.disabled, false);
  assert.equal(move.getAttribute("aria-pressed"), "false"); assert.equal(rotate.getAttribute("aria-pressed"), "true");
  assert.equal(move.title, "translated:" + reason);

  selection.setCapability({ translate: true, rotate: true });
  active = move; move.listeners.get("click")!({ detail: 1, target: move });
  assert.equal(selection.get().transformMode, "translate");
  assert.equal(move.getAttribute("aria-pressed"), "true");
  assert.equal(move.title, "Move W", "enabled capability restores the original tooltip");
  assert.equal(active, null); assert.equal(move.blurs, 1);
  const event = (key: string) => ({ key, target: active ?? new Element(), preventDefault() {} }) as unknown as KeyboardEvent;
  assert.equal(canUseStudioShortcut(event("E"), doc), true);
  keys.get("keydown")!(event("E"));
  assert.equal(selection.get().transformMode, "rotate");
  assert.deepEqual(changed.at(-1), ["rotate", "local"]);
  active = space; space.listeners.get("click")!({ detail: 1, target: space });
  assert.equal(selection.get().space, "world"); assert.equal(active, null);
  assert.equal(space.textContent, "translated:js.companion.rig_studio.toolbar.world");
  assert.deepEqual(changed.at(-1), ["rotate", "world"]);

  active = rotate; rotate.listeners.get("click")!({ detail: 0, target: rotate });
  assert.equal(active, rotate, "keyboard activation preserves focus");
  assert.equal(rotate.blurs, 0);
  selection.setCapability({ translate: false, rotate: false, translateReason: reason, rotateReason: reason });
  toolbar.sync();
  assert.equal(move.disabled, true); assert.equal(rotate.disabled, true);
});
