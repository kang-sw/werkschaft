import assert from "node:assert/strict";
import { test } from "node:test";
import { Element } from "./workspace-fixture.test.ts";
import { renderStudioInspector, FINE_SCRUB_MULTIPLIER, COARSE_SCRUB_MULTIPLIER } from "./inspector.ts";
import { groupTimeline } from "./timeline.ts";
import { extractNumericLiterals } from "./numbers.ts";
import type { ClipV2Document } from "../companion-clip-v2/validate.ts";

test("Shift and Alt scale drag, arrow and stepper gestures uniformly from each chip baseline", () => {
  assert.equal(FINE_SCRUB_MULTIPLIER, .1);
  assert.equal(COARSE_SCRUB_MULTIPLIER, 10);
  const scheduled = new Map<number, FrameRequestCallback>(); let frame = 0;
  Object.assign(globalThis, { document: { createElement: (tag: string) => new Element(tag) },
    requestAnimationFrame: (fn: FrameRequestCallback) => { scheduled.set(++frame, fn); return frame; },
    cancelAnimationFrame: (id: number) => scheduled.delete(id) });
  try {
    const modifiers = [
      [{}, 1], [{ shiftKey: true }, .1], [{ altKey: true }, 10],
      [{ shiftKey: true, altKey: true }, .1],
    ] as const;
    for (const step of [["expr", "happy", .5], ["ik", "hand_l", [1, 2, 3]], ["bone", "head", 10, 20, 30], ["at", .5]]) {
      const doc: ClipV2Document = { schema: "ws-companion-clip/v2", key: "scrub", steps: [step] };
      const literal = extractNumericLiterals(doc)[0]!;
      for (const action of ["drag", "ArrowUp", "ArrowDown", "plus", "minus"]) {
        for (const [modifier, multiplier] of modifiers) {
          const root = new Element(), calls: string[] = []; let actual = NaN;
          renderStudioInspector(root as unknown as HTMLElement, doc, groupTimeline(doc)[0], false, doc, "", false, {
            begin() { calls.push("begin"); }, end() { calls.push("end"); },
            number(_chip, value) { actual = value; calls.push("number"); },
            async source() {}, cue() {}, metadata() {}, error(error) { throw error; },
          }, { compact: true });
          const chip = root.querySelector(".rsa-chip")!;
          const emit = (node: Element, name: string, event: object) =>
            node.listeners.get(name)!({ preventDefault() {}, ...modifier, ...event });
          if (action === "drag") {
            emit(chip, "pointerdown", { button: 0, pointerId: 1, clientX: 100 });
            emit(chip, "pointermove", { pointerId: 1, clientX: 104 });
            emit(chip, "pointerup", { pointerId: 1 });
          } else if (action.startsWith("Arrow")) emit(chip, "keydown", { key: action });
          else emit(root.querySelectorAll(".rsa-step")[action === "plus" ? 1 : 0]!, "click", {});
          const sign = action === "ArrowDown" || action === "minus" ? -1 : 1;
          assert.ok(Math.abs(actual - (literal.value + sign * literal.step * multiplier)) < 1e-9,
            JSON.stringify({ step, action, modifier, actual }));
          assert.deepEqual(calls, ["begin", "number", "end"]);
          assert.equal(scheduled.size, 0);
        }
      }
    }
  } finally {
    delete (globalThis as { requestAnimationFrame?: unknown }).requestAnimationFrame;
    delete (globalThis as { cancelAnimationFrame?: unknown }).cancelAnimationFrame;
  }
});
