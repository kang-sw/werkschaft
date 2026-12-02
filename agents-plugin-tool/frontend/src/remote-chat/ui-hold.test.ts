import assert from "node:assert/strict";
import test from "node:test";
import { attachHoldConfirm, createHoldState } from "./ui-hold.ts";
import type { HoldClock } from "./ui-hold.ts";

class Clock implements HoldClock {
  time = 0; next = 0; jobs = new Map<number, { due: number; fn: () => void }>();
  now() { return this.time; }
  schedule(fn: () => void, delay: number) { const id = ++this.next; this.jobs.set(id, { due: this.time + delay, fn }); return id; }
  cancel(id: unknown) { this.jobs.delete(id as number); }
  advance(ms: number) {
    const target = this.time + ms;
    for (;;) {
      const job = [...this.jobs].sort((a, b) => a[1].due - b[1].due)[0]; if (!job || job[1].due > target) break;
      this.time = job[1].due; this.jobs.delete(job[0]); job[1].fn();
    }
    this.time = target;
  }
}
test("hold confirms at 1500ms once and has no idle timer", () => {
  const clock = new Clock(); let count = 0;
  const state = createHoldState(() => count++, { clock });
  assert.equal(clock.jobs.size, 0); state.begin(); state.begin(); assert.equal(clock.jobs.size, 1);
  clock.advance(1499); assert.equal(count, 0); assert.equal(state.holding, true);
  clock.advance(1); assert.equal(count, 1); assert.equal(state.holding, false); assert.equal(clock.jobs.size, 0);
  clock.advance(10000); assert.equal(count, 1);
});
function event(type: string, props: Record<string, unknown> = {}) {
  const e = new Event(type, { cancelable: true }); Object.assign(e, props); return e;
}
class Button extends EventTarget {
  disabled = false; textContent = "Revoke"; held = false;
  classList = { toggle: (_name: string, value: boolean) => { this.held = value; } };
  ownerDocument = Object.assign(new EventTarget(), { hidden: false, defaultView: { matchMedia: () => ({ matches: false }), confirm: () => true } });
  getAttribute() { return "Revoke?"; }
  focus() {}
}
test("pointerleave, Escape, blur, pointerup/cancel, keyup, hidden document and destroy all cancel the bound hold", () => {
  const cancellations = [event("pointerleave"), event("keydown", { key: "Escape" }), event("blur"), event("pointerup"), event("pointercancel"), event("keyup", { key: " " })];
  for (const cancellation of cancellations) {
    const clock = new Clock(); const btn = new Button(); let count = 0;
    const destroy = attachHoldConfirm(btn as unknown as HTMLButtonElement, () => count++, { clock });
    btn.dispatchEvent(event("pointerdown", { button: 0 })); clock.advance(1000); assert.equal(btn.held, true);
    btn.dispatchEvent(cancellation); clock.advance(1000); assert.equal(count, 0); assert.equal(clock.jobs.size, 0); assert.equal(btn.held, false);
    btn.dispatchEvent(event("keydown", { key: "Enter", repeat: false })); btn.ownerDocument.hidden = true; btn.ownerDocument.dispatchEvent(event("visibilitychange"));
    clock.advance(1600); assert.equal(count, 0);
    btn.dispatchEvent(event("pointerdown", { button: 0 })); destroy(); clock.advance(1600); assert.equal(count, 0); assert.equal(clock.jobs.size, 0);
  }
});
test("Space and Enter are accessible hold triggers and repeated keydowns do not restart the timer", () => {
  for (const key of [" ", "Enter"]) {
    const clock = new Clock(); const btn = new Button(); let count = 0;
    const destroy = attachHoldConfirm(btn as unknown as HTMLButtonElement, () => count++, { clock });
    const down = event("keydown", { key, repeat: false }); btn.dispatchEvent(down); assert.equal(down.defaultPrevented, true);
    clock.advance(1000); btn.dispatchEvent(event("keydown", { key, repeat: true })); clock.advance(500);
    assert.equal(count, 1); assert.equal(clock.jobs.size, 0); destroy();
  }
});
test("reduced motion uses an immediate explicit confirmation and never schedules motion", () => {
  const clock = new Clock(); let count = 0; let approved = false;
  const state = createHoldState(() => count++, { clock, reducedMotion: () => true, confirm: () => approved });
  state.begin(); assert.equal(count, 0); approved = true; state.begin(); assert.equal(count, 1); assert.equal(clock.jobs.size, 0); assert.equal(state.holding, false);
});
