import assert from "node:assert/strict";
import { test } from "node:test";
import { LocalDaemonHostAdapter } from "./adapters.ts";
import type { AdapterEvent, AdapterSocket } from "./adapters.ts";
import { entry, fixture } from "./broker-fixture.test.ts";
import { exportZeroSecretBackup, importZeroSecretBackup, MemoryStore } from "./storage.ts";
import type { ContactSession } from "./types.ts";

class FakeSocket implements AdapterSocket {
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: unknown }) => void) | null = null;
  onerror: (() => void) | null = null;
  onclose: ((event: { code?: number; reason?: string }) => void) | null = null;
  sent: string[] = [];
  closed = false;
  send(data: string): void { this.sent.push(data); }
  close(): void { this.closed = true; this.readyState = 3; }
  open(): void { this.readyState = 1; this.onopen?.(); }
  deliver(frame: unknown): void { this.onmessage?.({ data: JSON.stringify(frame) }); }
}

async function parseFrame(frame: unknown): Promise<{ events: AdapterEvent[]; closed: boolean }> {
  const sockets: FakeSocket[] = [];
  const timers = {
    setTimeout: (() => 1) as unknown as typeof globalThis.setTimeout,
    clearTimeout: (() => undefined) as unknown as typeof globalThis.clearTimeout,
  };
  const adapter = new LocalDaemonHostAdapter("local", {
    baseURL: "https://desk.example",
    socketFactory: () => {
      const s = new FakeSocket();
      sockets.push(s);
      return s;
    },
    timers,
  });
  const events: AdapterEvent[] = [];
  adapter.subscribe((e) => { events.push(e); });
  adapter.connect();
  sockets[0]!.open();
  sockets[0]!.deliver(frame);
  await new Promise<void>((resolve) => setTimeout(resolve, 10));
  const closed = sockets[0]!.closed;
  adapter.disconnect();
  return { events, closed };
}

test("adapter parses optional non-negative activity counts on snapshot, delta, and turn_status", async () => {
  const base = entry("s1");
  const snap = await parseFrame({
    v: 1, type: "directory_snapshot", ts: "2026-01-01T00:00:00Z",
    entries: [{ ...base, subagent_count: 2, background_task_count: 1 }, { ...entry("s2"), subagent_count: 0, background_task_count: 0 }, entry("s3")],
  });
  assert.equal(snap.closed, false);
  const snapEvent = snap.events.find((e) => e.type === "directory_snapshot");
  assert.ok(snapEvent && snapEvent.type === "directory_snapshot");
  assert.equal(snapEvent.entries[0]!.subagent_count, 2);
  assert.equal(snapEvent.entries[0]!.background_task_count, 1);
  assert.equal(snapEvent.entries[1]!.subagent_count, 0);
  assert.equal(snapEvent.entries[2]!.subagent_count, undefined);

  const delta = await parseFrame({
    v: 1, type: "directory_delta", ts: "2026-01-01T00:00:01Z",
    upsert: [{ ...base, subagent_count: 4, background_task_count: 0 }], remove: [],
  });
  assert.equal(delta.closed, false);
  const deltaEvent = delta.events.find((e) => e.type === "directory_delta");
  assert.ok(deltaEvent && deltaEvent.type === "directory_delta");
  assert.equal(deltaEvent.upsert[0]!.subagent_count, 4);
  assert.equal(deltaEvent.upsert[0]!.background_task_count, 0);

  const turn = await parseFrame({
    v: 1, type: "turn_status", event_id: "e1", conv_id: "", session_reply_id: "s1",
    status: "turn_busy", subagent_count: 3, background_task_count: 2, ts: "2026-01-01T00:00:02Z",
  });
  assert.equal(turn.closed, false);
  const turnEvent = turn.events.find((e) => e.type === "turn_status");
  assert.ok(turnEvent && turnEvent.type === "turn_status");
  assert.equal(turnEvent.subagent_count, 3);
  assert.equal(turnEvent.background_task_count, 2);
});

test("adapter rejects invalid activity counts on snapshot, delta, and turn_status", async () => {
  const invalidValues = [-1, 1.5, Number.POSITIVE_INFINITY, "2", null, true];
  for (const bad of invalidValues) {
    for (const key of ["subagent_count", "background_task_count"] as const) {
      const snapRes = await parseFrame({
        v: 1, type: "directory_snapshot", ts: "t",
        entries: [{ ...entry("s1"), [key]: bad }],
      });
      assert.equal(snapRes.closed, true, `snapshot should reject ${key}=${String(bad)}`);
      assert.equal(snapRes.events.some((e) => e.type === "directory_snapshot"), false);

      const deltaRes = await parseFrame({
        v: 1, type: "directory_delta", ts: "t",
        upsert: [{ ...entry("s1"), [key]: bad }], remove: [],
      });
      assert.equal(deltaRes.closed, true, `delta should reject ${key}=${String(bad)}`);
      assert.equal(deltaRes.events.some((e) => e.type === "directory_delta"), false);

      const turnRes = await parseFrame({
        v: 1, type: "turn_status", event_id: "e1", conv_id: "", session_reply_id: "s1",
        status: "turn_ended_no_reply", [key]: bad, ts: "t",
      });
      assert.equal(turnRes.closed, true, `turn_status should reject ${key}=${String(bad)}`);
      assert.equal(turnRes.events.some((e) => e.type === "turn_status"), false);
    }
  }
});

test("broker maintains activity counts across snapshot, delta, and partial turn_status updates", async () => {
  const f = await fixture(
    [entry("a", { subagent_count: 2, background_task_count: 1 }), entry("b")],
    [entry("c", { binding_mode: "remote_bound" })],
  );
  const contactA = () => f.broker.listContacts().find((c) => c.session_reply_id === "a")!;
  assert.equal(contactA().subagent_count, 2);
  assert.equal(contactA().background_task_count, 1);

  // turn_status omitting counts preserves snapshot counts.
  await f.local.emit({
    v: 1, type: "turn_status", event_id: "ts-1", conv_id: "", session_reply_id: "a",
    status: "turn_busy", ts: "2026-01-01T00:00:05Z",
  });
  await f.broker.idle();
  assert.equal(contactA().turn_state, "busy");
  assert.equal(contactA().subagent_count, 2);
  assert.equal(contactA().background_task_count, 1);

  // turn_status updating only background_task_count preserves subagent_count.
  await f.local.emit({
    v: 1, type: "turn_status", event_id: "ts-2", conv_id: "", session_reply_id: "a",
    status: "turn_busy", background_task_count: 4, ts: "2026-01-01T00:00:06Z",
  });
  await f.broker.idle();
  assert.equal(contactA().subagent_count, 2);
  assert.equal(contactA().background_task_count, 4);

  // turn_ended_no_reply with counts updates counts without mutating turn_state.
  await f.local.emit({
    v: 1, type: "turn_status", event_id: "ts-3", conv_id: "", session_reply_id: "a",
    status: "turn_ended_no_reply", subagent_count: 0, ts: "2026-01-01T00:00:07Z",
  });
  await f.broker.idle();
  assert.equal(contactA().turn_state, "busy");
  assert.equal(contactA().subagent_count, 0);
  assert.equal(contactA().background_task_count, 4);

  // turn_ended_no_reply without counts preserves existing counts.
  await f.local.emit({
    v: 1, type: "turn_status", event_id: "ts-4", conv_id: "", session_reply_id: "a",
    status: "turn_ended_no_reply", ts: "2026-01-01T00:00:08Z",
  });
  await f.broker.idle();
  assert.equal(contactA().background_task_count, 4);

  // directory_delta clears omitted counts back to undefined and sets present counts.
  await f.local.emit({
    v: 1, type: "directory_delta", ts: "2026-01-01T00:00:09Z",
    upsert: [entry("a", { subagent_count: 1 })], remove: [],
  });
  await f.broker.idle();
  assert.equal(contactA().subagent_count, 1);
  assert.equal(contactA().background_task_count, undefined);
  f.broker.close();
});

test("zero-secret backup preserves optional activity counts on contacts", async () => {
  const source = new MemoryStore();
  const c1: ContactSession = { ...entry("a", { subagent_count: 3, background_task_count: 2 }), host_id: "h1" };
  const c2: ContactSession = { ...entry("b"), host_id: "h1" };
  await source.putContact(c1);
  await source.putContact(c2);
  const backup = await exportZeroSecretBackup(source);
  const exportedA = backup.contacts.find((c) => c.session_reply_id === "a")!;
  const exportedB = backup.contacts.find((c) => c.session_reply_id === "b")!;
  assert.equal(exportedA.subagent_count, 3);
  assert.equal(exportedA.background_task_count, 2);
  assert.equal("subagent_count" in exportedB, false);
  assert.equal("background_task_count" in exportedB, false);

  const target = new MemoryStore();
  await importZeroSecretBackup(target, backup);
  const restoredA = (await target.listContacts()).find((c) => c.session_reply_id === "a")!;
  assert.equal(restoredA.subagent_count, 3);
  assert.equal(restoredA.background_task_count, 2);
});
