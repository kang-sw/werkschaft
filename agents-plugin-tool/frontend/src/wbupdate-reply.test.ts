import test from "node:test";
import assert from "node:assert/strict";
import { applyState, overflowing, toggle } from "./wbupdate-reply.ts";

class FakeElement {
  attrs = new Map<string, string>();
  hidden = true;
  button: FakeElement | null;
  prose: FakeElement | null;
  constructor(button: FakeElement | null = null, prose: FakeElement | null = null) { this.button = button; this.prose = prose; }
  hasAttribute(name: string): boolean { return this.attrs.has(name); }
  getAttribute(name: string): string | null { return this.attrs.get(name) ?? null; }
  setAttribute(name: string, value: string): void { this.attrs.set(name, value); }
  toggleAttribute(name: string, force: boolean): boolean {
    if (force) this.attrs.set(name, ""); else this.attrs.delete(name);
    return force;
  }
  closest(): FakeElement { return this; }
  querySelector(selector: string): FakeElement | null { return selector.includes("more") ? this.button : this.prose; }
}

const pair = (): { prose: Element; button: Element & { hidden: boolean } } => {
  const button = new FakeElement();
  button.setAttribute("aria-expanded", "false");
  const prose = new FakeElement(button);
  const reply = new FakeElement(button, prose);
  (button as unknown as { closest: () => FakeElement }).closest = () => reply;
  return { prose: prose as unknown as Element, button: button as unknown as Element & { hidden: boolean } };
};

test("collapsed boxes overflow only past their clamped height, open boxes past five lines", () => {
  assert.equal(overflowing(false, 101, 101, 20.25), false);
  assert.equal(overflowing(false, 102, 101, 20.25), false, "one pixel of rounding stays clamped");
  assert.equal(overflowing(false, 122, 101, 20.25), true);
  assert.equal(overflowing(true, 101, 101, 20.25), false, "exactly five lines needs no expander");
  assert.equal(overflowing(true, 122, 122, 20.25), true);
  assert.equal(overflowing(true, 50, 50, -1), true, "an unreadable line height keeps the collapse control");
});

test("applyState writes only when the measured state differs", () => {
  const { prose, button } = pair();
  assert.equal(applyState({ prose, more: false }), 0, "short replies keep the server markup untouched");
  assert.equal(applyState({ prose, more: true }), 2);
  assert.equal(prose.hasAttribute("data-more"), true);
  assert.equal(button.hidden, false);
  assert.equal(applyState({ prose, more: true }), 0, "a repeated measurement is a no-op");
  assert.equal(applyState({ prose, more: false }), 2);
  assert.equal(button.hidden, true);
});

test("toggle flips aria-expanded and data-open together", () => {
  const { prose, button } = pair();
  assert.equal(toggle(button), true);
  assert.equal(button.getAttribute("aria-expanded"), "true");
  assert.equal(prose.hasAttribute("data-open"), true);
  assert.equal(toggle(button), false);
  assert.equal(button.getAttribute("aria-expanded"), "false");
  assert.equal(prose.hasAttribute("data-open"), false);
});
