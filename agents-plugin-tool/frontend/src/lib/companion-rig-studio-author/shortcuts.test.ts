import assert from "node:assert/strict";
import { test } from "node:test";
import { canUseStudioShortcut } from "./shortcuts.ts";
import { mountStudioToolbar } from "./toolbar.ts";

function fixture() {
  const keys = new Map<string, (event: KeyboardEvent) => void>();
  let modal = false, hidden = false, interactive = false, prevented = false;
  const modals = [{ closest: () => hidden ? {} : null, getAttribute: () => null }];
  const root = { querySelectorAll: () => [], getBoundingClientRect: () => ({ bottom: 0 }) };
  const doc = {
    getElementById: (id: string) => id === "studioViewportToolbar" ? root : null,
    querySelectorAll: () => modal ? modals : [],
    addEventListener: (name: string, fn: (event: KeyboardEvent) => void) => keys.set(name, fn),
  } as unknown as Document;
  const event = (key: string, extra: object = {}) => ({
    key, target: { closest: () => interactive ? {} : null },
    preventDefault() { prevented = true; }, ...extra,
  } as unknown as KeyboardEvent);
  return { doc, keys, event, get prevented() { return prevented; },
    modal(on: boolean, isHidden = false) { modal = on; hidden = isHidden; },
    interactive(on: boolean) { interactive = on; } };
}
test("E W K share the classic interactive-ancestor and visible-modal shortcut guards", () => {
  const f = fixture();
  let mode = "", commits = 0;
  mountStudioToolbar({} as Parameters<typeof mountStudioToolbar>[0], {
    transform(next) { mode = next; }, key() { commits++; },
  }, f.doc);
  const key = f.keys.get("keydown")!;
  key(f.event("W")); assert.equal(mode, "translate");
  key(f.event("E")); assert.equal(mode, "rotate");
  key(f.event("K")); assert.equal(commits, 1); assert.equal(f.prevented, true);
  f.interactive(true);
  for (const name of ["E", "W", "K"]) key(f.event(name));
  assert.equal(mode, "rotate"); assert.equal(commits, 1);
  f.interactive(false); f.modal(true);
  for (const name of ["E", "W", "K"]) key(f.event(name));
  assert.equal(commits, 1);
  f.modal(true, true); key(f.event("K")); assert.equal(commits, 2);
});
test("author shortcuts leave modifiers, repeats and already-handled events alone", () => {
  const f = fixture();
  for (const extra of [{ ctrlKey: true }, { metaKey: true }, { altKey: true }, { repeat: true }, { defaultPrevented: true }]) {
    assert.equal(canUseStudioShortcut(f.event("K", extra), f.doc), false);
  }
  assert.equal(canUseStudioShortcut(f.event("K"), f.doc), true);
});
