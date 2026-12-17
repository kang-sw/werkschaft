import assert from "node:assert/strict";
import test from "node:test";
import { mountStudioChatPane, STUDIO_CHAT_AUTO_COLLAPSE_PX } from "./agent-view.ts";

class FakeEl {
  readonly attrs = new Map<string, string>();
  readonly classes = new Set<string>();
  readonly listeners = new Map<string, () => void>();
  classList = {
    add: (name: string) => { this.classes.add(name); },
    contains: (name: string) => this.classes.has(name),
    toggle: (name: string, force?: boolean) => {
      const on = force ?? !this.classes.has(name);
      if (on) this.classes.add(name); else this.classes.delete(name);
      return on;
    },
  };
  setAttribute(name: string, value: string) { this.attrs.set(name, value); }
  addEventListener(type: string, fn: () => void) { this.listeners.set(type, fn); }
  click() { this.listeners.get("click")?.(); }
}

function fixture() {
  const els = { studioApp: new FakeEl(), studioChatToggle: new FakeEl(), studioChatCollapse: new FakeEl() };
  const doc = { getElementById: (id: string) => (els as Record<string, FakeEl>)[id] ?? null } as unknown as Document;
  return { els, doc };
}

test("mountStudioChatPane collapses the chat below 1100px and the toggle mirrors the state", () => {
  const { els, doc } = fixture();
  let collapsed = 0;
  mountStudioChatPane(doc, STUDIO_CHAT_AUTO_COLLAPSE_PX - 1, () => { collapsed++; });
  assert.equal(collapsed, 1);
  assert.equal(els.studioApp.classes.has("rsa-chat-collapsed"), true);
  assert.equal(els.studioChatToggle.attrs.get("aria-pressed"), "false");
  assert.equal(els.studioChatToggle.classes.has("rs-on"), false);
  els.studioChatToggle.click();
  assert.equal(els.studioApp.classes.has("rsa-chat-collapsed"), false, "✦ restores at any width");
  assert.equal(els.studioChatToggle.attrs.get("aria-pressed"), "true");
  assert.equal(collapsed, 1, "reopening leaves holds alone");
  els.studioChatCollapse.click();
  assert.equal(collapsed, 2, "collapsing retires active holds");
  assert.equal(els.studioApp.classes.has("rsa-chat-collapsed"), true);
  assert.equal(els.studioChatToggle.attrs.get("aria-pressed"), "false", "header collapse keeps the toggle in sync");
});

test("mountStudioChatPane keeps the chat open at wide viewports", () => {
  const { els, doc } = fixture();
  mountStudioChatPane(doc, STUDIO_CHAT_AUTO_COLLAPSE_PX);
  assert.equal(els.studioApp.classes.has("rsa-chat-collapsed"), false);
  assert.equal(els.studioChatToggle.attrs.get("aria-pressed"), "true");
  els.studioChatToggle.click();
  assert.equal(els.studioApp.classes.has("rsa-chat-collapsed"), true);
});
