import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { LiveEvent } from './api.ts';
import { EphemeralLines } from './controller-ephemeral.ts';

// One pending timer at most, run by hand.
function clock() {
  const state = { run: null as (() => void) | null, delay: 0 };
  const setTimeout = (run: () => void, delay: number): number => { state.run = run; state.delay = delay; return 1; };
  const clearTimeout = (): void => { state.run = null; };
  Object.defineProperty(globalThis, 'window', { value: { wsT: (key: string, ...args: unknown[]) => [key, ...args].join(' '), setTimeout, clearTimeout }, configurable: true });
  return state;
}
const start = Date.parse('2026-01-01T00:00:00Z');
const event = (user: string, lasts: number, payload: Record<string, unknown> = {}): LiveEvent =>
  ({ plugin_id: 'p', payload: { kind: 'typing', conv_id: 'a', workspace_id: 'w', ext_user_id: user, expires_at: new Date(start + lasts).toISOString(), ...payload } }) as unknown as LiveEvent;
function fixture() {
  const timer = clock(), line = { textContent: '' }, room = { conversation_ext_id: 'a' }, shown = { active: true };
  const lines = new EphemeralLines(() => shown.active, () => ({ ephemeral: line as HTMLElement, options: { room } }));
  const receive = (e: LiveEvent, caps = ['typing', 'presence']): void => lines.receive(e, { plugin: 'p', workspace: 'w', caps: new Set(caps) });
  return { timer, line, room, shown, lines, receive };
}

test('ephemeral lines expire one by one and leave no timer behind', t => {
  t.mock.timers.enable({ apis: ['Date'], now: start });
  const f = fixture(); f.receive(event('ann', 1000)); f.receive(event('bob', 3000));
  assert.equal(f.line.textContent, 'js.extchat.typing ann · js.extchat.typing bob'); assert.equal(f.timer.delay, 1000);
  t.mock.timers.setTime(start + 1000); f.timer.run!(); assert.equal(f.line.textContent, 'js.extchat.typing bob'); assert.equal(f.timer.delay, 2000);
  f.timer.run = null; t.mock.timers.setTime(start + 3000); f.lines.render(); assert.equal(f.line.textContent, ''); assert.equal(f.timer.run, null);
});

test('ephemeral events outside the shown room, its scope or its capabilities are ignored', t => {
  t.mock.timers.enable({ apis: ['Date'], now: start });
  const f = fixture();
  f.receive(event('ann', 1000), ['presence']); f.receive(event('ann', 0)); f.receive(event('ann', 1000, { workspace_id: 'other' }));
  f.receive(event('ann', 1000, { conv_id: 'b' })); f.receive(event('ann', 1000, { kind: 'unknown' })); f.receive({ ...event('ann', 1000), plugin_id: 'q' });
  assert.equal(f.lines.lines.size, 0); assert.equal(f.timer.run, null);
  // Presence without a room belongs to every room of the workspace.
  f.receive(event('ann', 1000)); f.receive(event('bob', 1000, { kind: 'presence', conv_id: '' }));
  f.room.conversation_ext_id = 'b'; f.lines.render(); assert.equal(f.line.textContent, 'js.extchat.presence bob');
});

test('a hidden target neither takes ephemeral events nor keeps a timer', t => {
  t.mock.timers.enable({ apis: ['Date'], now: start });
  const f = fixture(); f.receive(event('ann', 1000)); assert(f.timer.run);
  f.shown.active = false; f.lines.render(); assert.equal(f.timer.run, null);
  f.receive(event('bob', 1000)); assert.equal(f.lines.lines.size, 1); assert.equal(f.timer.run, null);
  f.shown.active = true; f.lines.render(); assert(f.timer.run); f.lines.clear(); assert.equal(f.timer.run, null); assert.equal(f.lines.lines.size, 0);
});
