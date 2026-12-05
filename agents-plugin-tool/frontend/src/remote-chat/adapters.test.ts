import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import test from "node:test";
import {
  LocalDaemonHostAdapter, LocalRemoteAPI, RemoteRelayHostAdapter, RemoteRequestError, redeemPairingURI,
} from "./adapters.ts";
import type { AdapterEvent, AdapterSocket, AdapterTimers, SocketFactory } from "./adapters.ts";
import {
  decodeBase64URL, deriveDirectionalKeys, deriveSharedKey, encodeBase64URL, encodeWsAuthProtocol,
  generateX25519KeyPair, normalizeWireEnvelopeId, openEnvelope, openWire, sealEnvelope, sealWire,
} from "./crypto.ts";
import type { HostEnvelope, HostRecord, MessageEnvelope, SessionDirectoryEntry } from "./types.ts";

function deferred<T = void>(): { promise: Promise<T>; resolve: (value: T) => void; reject: (error: unknown) => void } {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

class FakeTimers implements AdapterTimers {
  now = 0;
  private id = 0;
  readonly pending = new Map<number, { at: number; delay: number; callback: () => void }>();
  private watchers: { delay: number; resolve: () => void }[] = [];
  setTimeout(callback: () => void, delay: number): number {
    const id = ++this.id;
    this.pending.set(id, { at: this.now + delay, delay, callback });
    for (const watcher of this.watchers.filter((watcher) => watcher.delay === delay)) watcher.resolve();
    this.watchers = this.watchers.filter((watcher) => watcher.delay !== delay);
    return id;
  }
  clearTimeout(timer: unknown): void { this.pending.delete(timer as number); }
  scheduled(delay: number): Promise<void> {
    if ([...this.pending.values()].some((timer) => timer.delay === delay)) return Promise.resolve();
    return new Promise((resolve) => this.watchers.push({ delay, resolve }));
  }
  advance(ms: number): void {
    const until = this.now + ms;
    for (;;) {
      const next = [...this.pending].filter(([, timer]) => timer.at <= until).sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
      if (!next) break;
      this.now = next[1].at;
      this.pending.delete(next[0]);
      next[1].callback();
    }
    this.now = until;
  }
}

class FakeSocket implements AdapterSocket {
  readyState = 0;
  onopen: AdapterSocket["onopen"] = null;
  onmessage: AdapterSocket["onmessage"] = null;
  onclose: AdapterSocket["onclose"] = null;
  onerror: AdapterSocket["onerror"] = null;
  readonly sent: string[] = [];
  readonly closed = deferred<number>();
  private watchers: { predicate: (raw: string) => boolean; resolve: (raw: string) => void }[] = [];
  send(raw: string): void {
    assert.equal(this.readyState, 1);
    this.sent.push(raw);
    for (const watcher of this.watchers.filter((watcher) => watcher.predicate(raw))) watcher.resolve(raw);
    this.watchers = this.watchers.filter((watcher) => !watcher.predicate(raw));
  }
  open(): void { this.readyState = 1; this.onopen?.(new Event("open")); }
  message(value: unknown): void {
    const data = typeof value === "string" ? value : JSON.stringify(value);
    this.onmessage?.(new MessageEvent("message", { data }));
  }
  close(code = 1000): void { this.readyState = 3; this.closed.resolve(code); }
  serverClose(code: number): void { this.close(code); this.onclose?.({ code } as CloseEvent); }
  waitForSend(predicate: (raw: string) => boolean): Promise<string> {
    const existing = this.sent.find(predicate);
    if (existing !== undefined) return Promise.resolve(existing);
    return new Promise((resolve) => this.watchers.push({ predicate, resolve }));
  }
  json(): Record<string, unknown>[] {
    return this.sent.filter((raw) => raw.startsWith("{")).map((raw: string) => JSON.parse(raw) as Record<string, unknown>);
  }
}
function sockets(): { factory: SocketFactory; all: FakeSocket[]; urls: string[]; protocols: (string[] | undefined)[] } {
  const all: FakeSocket[] = [];
  const urls: string[] = [];
  const protocols: (string[] | undefined)[] = [];
  return { all, urls, protocols, factory: (url, protocolsArg) => {
    const socket = new FakeSocket();
    all.push(socket); urls.push(url); protocols.push(protocolsArg);
    return socket;
  } };
}
const ts = "2026-12-02T00:00:00Z";
function message(overrides: Partial<MessageEnvelope> = {}): MessageEnvelope {
  return { v: 1, type: "message", event_id: "human:event/1", conv_id: "conv-1", conv_kind: "group",
    session_reply_id: "session-1", room_title: "Room", sender: "Human", members: "Agent A",
    text: "hello", ts, ...overrides };
}
function reply(seq = 1, conv_id = "conv-1"): HostEnvelope {
  return { v: 1, type: "reply", event_id: "reply-" + seq, conv_id, session_reply_id: "session-1", handle: "a", text: "answer", ts, seq };
}
const ackAt = (seq: number) => (raw: string) => raw === JSON.stringify({ type: "ack", up_to_seq: seq });
function nextEvent(adapter: { subscribe: (listener: (event: AdapterEvent) => void) => () => void }, type: AdapterEvent["type"]): Promise<AdapterEvent> {
  return new Promise((resolve) => {
    const unsubscribe = adapter.subscribe((event) => { if (event.type === type) { unsubscribe(); resolve(event); } });
  });
}

test("local restores conversation claims and ACKs only owned rows after all listeners persist", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new LocalDaemonHostAdapter("this-pc", { socketFactory: ws.factory, timers, baseURL: "https://127.0.0.1:7000/dashboard" });
  adapter.ownConversation("restored");
  adapter.connect();
  const socket = ws.all[0]!;
  socket.open();
  assert.equal(ws.urls[0], "wss://127.0.0.1:7000/api/remote/local/ws");
  assert.equal(ws.protocols[0], undefined);
  assert.deepEqual(socket.json(), [{ type: "claim", conv_id: "restored" }]);
  await adapter.send(message());
  assert.deepEqual(socket.json().slice(1), [{ type: "claim", conv_id: "conv-1" }, message()]);
  const entered = deferred(), first = deferred(), second = deferred();
  adapter.subscribe(async (event) => { if (event.type === "reply") { entered.resolve(); await first.promise; } });
  adapter.subscribe(async (event) => { if (event.type === "reply") await second.promise; });
  socket.message(reply(4));
  await entered.promise;
  assert.equal(socket.json().some((frame) => frame.type === "ack"), false);
  first.resolve();
  await setImmediate();
  assert.equal(socket.json().some((frame) => frame.type === "ack"), false);
  second.resolve();
  const ack = await socket.waitForSend((raw) => raw.includes('"up_to_seq":4'));
  assert.deepEqual(JSON.parse(ack), { type: "ack", conv_id: "conv-1", up_to_seq: 4 });
  socket.message(reply(5, "other-drawer"));
  // A subsequent persisted progress frame is the serialization boundary.
  const progress = nextEvent(adapter, "cf_deploy_progress");
  socket.message({ type: "cf_deploy_progress", job_id: "job", state: "running", step: "oauth", oauth_url: "https://dash.cloudflare.com/login" });
  await progress;
  assert.equal(socket.json().some((frame) => frame.up_to_seq === 5), false);
  await adapter.ack("other-drawer", 9);
  assert.equal(socket.json().some((frame) => frame.up_to_seq === 9), false);
  socket.serverClose(1006);
  timers.advance(1000);
  ws.all[1]!.open();
  assert.deepEqual(ws.all[1]!.json(), [{ type: "claim", conv_id: "restored" }, { type: "claim", conv_id: "conv-1" }]);
  adapter.disconnect();
  assert.equal(timers.pending.size, 0);
});

test("local JSON heartbeat consumes pong, answers ping and reconnects a silent socket", async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new LocalDaemonHostAdapter("pc", { socketFactory: ws.factory, timers, heartbeatMs: 90000 });
  adapter.connect(); ws.all[0]!.open();
  timers.advance(25000);
  assert.deepEqual(ws.all[0]!.sent, ['{"type":"ping"}']);
  ws.all[0]!.message('{ "type": "pong" }');
  timers.advance(25000);
  assert.equal(ws.all[0]!.readyState, 1);
  ws.all[0]!.message({ type: "ping" });
  assert.equal(ws.all[0]!.sent.at(-1), '{"type":"pong"}');
  timers.advance(25000);
  assert.equal(ws.all[0]!.readyState, 3);
  timers.advance(1000);
  assert.equal(ws.all.length, 2);
  adapter.disconnect();
});

test("local listener failure closes the socket without an ACK", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new LocalDaemonHostAdapter("pc", { socketFactory: ws.factory, timers });
  adapter.ownConversation("conv-1");
  adapter.subscribe((event) => { if (event.type === "reply") throw new Error("storage full"); });
  adapter.connect(); ws.all[0]!.open(); ws.all[0]!.message(reply());
  assert.equal(await ws.all[0]!.closed.promise, 1011);
  assert.equal(ws.all[0]!.json().some((frame) => frame.type === "ack"), false);
  adapter.disconnect();
});

test("local helpers match every daemon route and snake_case request schema", async () => {
  const calls: { url: string; init: RequestInit }[] = [];
  const api = new LocalRemoteAPI({ baseURL: "http://127.0.0.1:7070", fetch: async (url, init = {}) => {
    calls.push({ url: String(url), init }); return Response.json({});
  } });
  await api.listSessions();
  await api.setSessionBinding("session", "remote_bound");
  await api.serveStatus();
  const config = { transport_kind: "direct_relay_ws" as const, relay_url: "https://relay.example", host_token: "secret", host_name: "PC" };
  await api.configureServe(config);
  await api.checkHealth(config.relay_url, config.host_token);
  await api.startCFDeploy("account");
  await api.verifyPendingCFDeploy();
  await api.disconnectRemote();
  await api.teardownCFWorker();
  await api.teardownCFWorker("account");
  await api.cfDeployStatus();
  await api.cancelCFDeploy();
  await api.createPairing();
  await api.listDevices();
  await api.revokeDevice("dev-1");
  assert.deepEqual(calls.map(({ url, init }) => [new URL(url).pathname, init.method, init.body === undefined ? undefined : JSON.parse(String(init.body))]), [
    ["/api/remote/sessions", "GET", undefined],
    ["/api/remote/sessions/session/binding", "PUT", { binding_mode: "remote_bound" }],
    ["/api/remote/serve/status", "GET", undefined],
    ["/api/remote/serve/config", "PUT", config],
    ["/api/remote/serve/health", "POST", { relay_url: config.relay_url, host_token: "secret" }],
    ["/api/remote/serve/cf-deploy/start", "POST", { account_id: "account" }],
    ["/api/remote/serve/cf-deploy/verify", "POST", {}],
    ["/api/remote/serve/disconnect", "POST", {}],
    ["/api/remote/serve/cf-deploy/teardown", "POST", {}],
    ["/api/remote/serve/cf-deploy/teardown", "POST", { account_id: "account" }],
    ["/api/remote/serve/cf-deploy/status", "GET", undefined],
    ["/api/remote/serve/cf-deploy/cancel", "POST", {}],
    ["/api/remote/pair/create", "POST", {}],
    ["/api/remote/devices", "GET", undefined],
    ["/api/remote/devices/dev-1", "DELETE", undefined],
  ]);
  assert.ok(calls.every(({ init }) => init.credentials === "same-origin" && init.cache === "no-store"));
});

const hostKeys = generateX25519KeyPair(new Uint8Array(32).fill(7));
const deviceKeys = generateX25519KeyPair(new Uint8Array(32).fill(9));
function host(overrides: Partial<HostRecord> = {}): HostRecord {
  return { host_id: "host-1", host_name: "PC", relay_url: "https://relay.example/prefix",
    host_public_key: encodeBase64URL(hostKeys.publicKey), device_private_key: encodeBase64URL(deviceKeys.privateKey),
    device_public_key: encodeBase64URL(deviceKeys.publicKey), slot_id: "dev-1", slot_token: encodeBase64URL(new Uint8Array(32).fill(3)),
    last_seq: 0, is_local: false, status: "paired", updated_at: ts, ...overrides };
}
async function remoteFrame(envelope: HostEnvelope, seq: number): Promise<Record<string, unknown>> {
  const keys = await deriveDirectionalKeys(hostKeys.privateKey, deviceKeys.publicKey, "host-1", "dev-1");
  const id = "wire-" + seq;
  return { type: "envelope", seq, envelope_id: id,
    ciphertext: sealEnvelope(keys.h2d, "host-1", "dev-1", "h2d", id, new TextEncoder().encode(JSON.stringify(envelope)), new Uint8Array(24).fill(seq)) };
}

test("remote subprotocol auth, literal heartbeat and recipient-specific encryption round trip", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), record = host({ last_seq: 12 });
  const adapter = new RemoteRelayHostAdapter(record, { socketFactory: ws.factory, timers });
  adapter.connect(); ws.all[0]!.open();
  const url = new URL(ws.urls[0]!);
  assert.equal(url.href, "wss://relay.example/prefix/v1/hosts/host-1/ws/device?slot=dev-1&after_seq=12");
  assert.equal(url.href.includes(record.slot_token!), false);
  assert.deepEqual(ws.protocols[0], ["ws-remote-relay.v1", encodeWsAuthProtocol(record.slot_token!)]);
  timers.advance(20000);
  assert.equal(ws.all[0]!.sent[0], "ping");
  ws.all[0]!.message("pong");
  timers.advance(20000);
  assert.equal(ws.all[0]!.readyState, 1);
  ws.all[0]!.message("ping");
  assert.equal(ws.all[0]!.sent.at(-1), "pong");
  const first = message(), second = message({ session_reply_id: "session-2" });
  await adapter.send(first);
  await adapter.send(second);
  await adapter.send(first);
  const frames = ws.all[0]!.json();
  assert.notEqual(frames[0]!.envelope_id, frames[1]!.envelope_id);
  assert.equal(frames[0]!.envelope_id, frames[2]!.envelope_id);
  assert.equal(frames[0]!.envelope_id, await normalizeWireEnvelopeId(JSON.stringify([first.event_id, first.session_reply_id])));
  const keys = await deriveDirectionalKeys(hostKeys.privateKey, deviceKeys.publicKey, "host-1", "dev-1");
  for (const [i, expected] of [first, second, first].entries()) {
    const frame = frames[i]!;
    const plain = openEnvelope(keys.d2h, "host-1", "dev-1", "d2h", String(frame.envelope_id), String(frame.ciphertext));
    assert.deepEqual(JSON.parse(new TextDecoder().decode(plain)), expected);
    assert.throws(() => openEnvelope(keys.h2d, "host-1", "dev-1", "h2d", String(frame.envelope_id), String(frame.ciphertext)));
  }
  adapter.disconnect();
});

test("remote serializes decrypt, all listener writes, durable cursor and explicit ACK; tags replay", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const entered = deferred(), release = deferred(), cursorEntered = deferred(), cursorRelease = deferred();
  const order: string[] = [], events: AdapterEvent[] = [];
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers, now: () => ts,
    persistHost: async (next) => { order.push("cursor:" + next.last_seq); if (next.last_seq === 1) { cursorEntered.resolve(); await cursorRelease.promise; } },
  });
  adapter.subscribe(async (event) => {
    if (event.type === "reply") { order.push("persist:" + event.relaySeq); if (event.relaySeq === 1) { entered.resolve(); await release.promise; } }
    events.push(event);
  });
  adapter.connect(); const socket = ws.all[0]!; socket.open();
  socket.message({ type: "gap_detected", earliest_seq: 1 });
  socket.message(await remoteFrame(reply(90), 1));
  socket.message(await remoteFrame(reply(91), 2));
  socket.message({ type: "flush_complete", head_seq: 2 });
  socket.message(await remoteFrame(reply(92), 3));
  await entered.promise;
  assert.deepEqual(order, ["persist:1"]);
  assert.equal(adapter.hostRecord.last_seq, 0);
  assert.equal(socket.json().some((frame) => frame.type === "ack"), false);
  release.resolve(); await cursorEntered.promise;
  assert.equal(adapter.hostRecord.last_seq, 0);
  assert.equal(socket.json().some((frame) => frame.type === "ack"), false);
  cursorRelease.resolve();
  await socket.waitForSend(ackAt(3));
  assert.deepEqual(order, ["persist:1", "cursor:1", "persist:2", "cursor:2", "persist:3", "cursor:3"]);
  assert.deepEqual(events.filter((event) => event.type === "reply").map((event) => [event.relaySeq, event.seq, event.fromFlush]), [[1, 90, true], [2, 91, true], [3, 92, false]]);
  assert.equal(events.some((event) => event.type === "gap_detected"), false);
  assert.ok(events.some((event) => event.type === "flush_complete" && event.headSeq === 2));
  assert.deepEqual(socket.json(), [{ type: "ack", up_to_seq: 1 }, { type: "ack", up_to_seq: 2 }, { type: "ack", up_to_seq: 3 }]);
  await assert.rejects(adapter.ack("conv-1", 4), /unpersisted/);
  socket.serverClose(1006); timers.advance(1000);
  assert.equal(new URL(ws.urls[1]!).searchParams.get("after_seq"), "3");
  adapter.disconnect();
});

test("failed event persistence cannot be overtaken by later frames or advance reconnect cursor", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), entered = deferred(), release = deferred();
  const seen: number[] = [], cursors: number[] = [];
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers,
    persistHost: async (next) => { cursors.push(next.last_seq); },
  });
  adapter.subscribe(async (event) => { if (event.type === "reply") {
    seen.push(event.relaySeq!); entered.resolve(); await release.promise; throw new Error("disk full");
  } });
  adapter.connect(); const socket = ws.all[0]!; socket.open();
  socket.message(await remoteFrame(reply(), 1)); socket.message(await remoteFrame(reply(2), 2));
  await entered.promise; release.resolve();
  await socket.closed.promise;
  assert.deepEqual(seen, [1]); assert.deepEqual(cursors, []);
  assert.deepEqual(socket.json(), []); assert.equal(adapter.hostRecord.last_seq, 0);
  timers.advance(1000);
  assert.equal(new URL(ws.urls[1]!).searchParams.get("after_seq"), "0");
  adapter.disconnect();
});

test("durable host cursor failure leaves data replayable and unacknowledged", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers,
    persistHost: async () => { throw new Error("IndexedDB aborted"); },
  });
  adapter.subscribe(() => {});
  adapter.connect(); ws.all[0]!.open();
  ws.all[0]!.message(await remoteFrame(reply(), 1));
  await ws.all[0]!.closed.promise;
  assert.deepEqual(ws.all[0]!.json(), []);
  assert.equal(adapter.hostRecord.last_seq, 0);
  adapter.disconnect();
});

test("reconnect joins pending persistence and replays from the durable cursor with fresh flush tags", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), entered = deferred(), release = deferred();
  const events: AdapterEvent[] = [], cursors: number[] = [];
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers,
    persistHost: async (next) => { cursors.push(next.last_seq); },
  });
  adapter.subscribe(async (event) => {
    if (event.type === "reply" && event.relaySeq === 1) { entered.resolve(); await release.promise; }
    events.push(event);
  });
  adapter.connect(); const old = ws.all[0]!; old.open();
  const first = await remoteFrame(reply(), 1);
  old.message(first); await entered.promise;
  old.serverClose(1006); timers.advance(1000);
  const fresh = ws.all[1]!; fresh.open();
  assert.equal(new URL(ws.urls[1]!).searchParams.get("after_seq"), "0");
  fresh.message(first);
  fresh.message(await remoteFrame(reply(2), 2));
  fresh.message({ type: "flush_complete", head_seq: 2 });
  fresh.message(await remoteFrame(reply(3), 3));
  assert.deepEqual(cursors, []);
  // Heartbeats bypass the persistence chain, including on the fresh socket.
  timers.advance(20000); fresh.message("pong");
  release.resolve();
  await fresh.waitForSend(ackAt(3));
  assert.deepEqual(old.json(), []);
  assert.deepEqual(cursors, [1, 2, 3]);
  assert.deepEqual(events.filter((event) => event.type === "reply").map((event) => [event.relaySeq, event.fromFlush]), [[1, true], [2, true], [3, false]]);
  adapter.disconnect();
});

test("send started on a disconnected socket never transfers its ciphertext to a newer socket", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers });
  adapter.connect(); ws.all[0]!.open();
  const sending = adapter.send(message());
  const rejected = assert.rejects(sending, /disconnected/);
  adapter.disconnect(); adapter.connect(); ws.all[1]!.open();
  await rejected;
  assert.deepEqual(ws.all[0]!.sent, []); assert.deepEqual(ws.all[1]!.sent, []);
  adapter.disconnect();
});

test("send invoked before connect rejects even when a socket opens immediately afterward", async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers });
  const sending = adapter.send(message());
  adapter.connect(); ws.all[0]!.open();
  await assert.rejects(sending, /disconnected/);
  assert.deepEqual(ws.all[0]!.sent, []);
  adapter.disconnect();
});

test("remote directory envelopes are encrypted, persisted and acknowledged like replies", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), events: AdapterEvent[] = [];
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers });
  adapter.subscribe((event) => { events.push(event); });
  adapter.connect(); ws.all[0]!.open();
  ws.all[0]!.message(await remoteFrame({ v: 1, type: "directory_snapshot", entries: [], ts }, 1));
  ws.all[0]!.message(await remoteFrame({ v: 1, type: "directory_delta", upsert: [], remove: ["session-1"], ts }, 2));
  await ws.all[0]!.waitForSend(ackAt(2));
  assert.deepEqual(events.filter((event) => event.type !== "state"), [
    { v: 1, type: "directory_snapshot", entries: [], ts, fromFlush: true, relaySeq: 1 },
    { v: 1, type: "directory_delta", upsert: [], remove: ["session-1"], ts, fromFlush: true, relaySeq: 2 },
  ]);
  adapter.disconnect();
});

function directoryEntry(): SessionDirectoryEntry {
  return { session_reply_id: "session-1", session_label: "Agent", dir_name: "project", branch_name: "feature",
    harness: "codex", hosted: true, binding_mode: "remote_bound", delivery_mode: "auto-wake",
    turn_state: "idle", status: "active", updated_at: ts };
}

test("malformed encrypted host fields are never delivered, persisted or ACKed and reconnect from unchanged cursor", { timeout: 5000 }, async () => {
  const common = { v: 1, event_id: "event-1", conv_id: "conv-1", session_reply_id: "session-1", seq: 1, ts };
  const invalid: [string, Record<string, unknown>][] = [
    ["reply text", { ...reply(), text: 42 }],
    ["reply handle", { ...reply(), handle: null }],
    ["receipt original event", { ...common, type: "receipt", status: "consumed_by_cli", reason: "" }],
    ["receipt status", { ...common, type: "receipt", orig_event_id: "original", status: "unknown", reason: "" }],
    ["receipt reason", { ...common, type: "receipt", orig_event_id: "original", status: "rejected", reason: false }],
    ["turn status", { ...common, type: "turn_status", status: "unknown" }],
    ["system notice text", { ...common, type: "system_notice", text: {} }],
    ["directory snapshot entry", { v: 1, type: "directory_snapshot", entries: [null], ts }],
    ["directory delta entry", { v: 1, type: "directory_delta", upsert: [{}], remove: [], ts }],
    ["directory removal", { v: 1, type: "directory_delta", upsert: [], remove: [42], ts }],
  ];
  for (const field of ["session_reply_id", "session_label", "dir_name", "branch_name", "harness", "hosted", "binding_mode", "delivery_mode", "turn_state", "status", "updated_at"]) {
    const entry: Record<string, unknown> = { ...directoryEntry() };
    delete entry[field];
    invalid.push(["directory missing " + field, { v: 1, type: "directory_snapshot", entries: [entry], ts }]);
  }
  for (const field of ["binding_mode", "delivery_mode", "turn_state"]) {
    invalid.push(["directory unknown " + field, { v: 1, type: "directory_delta", upsert: [{ ...directoryEntry(), [field]: "unknown" }], remove: [], ts }]);
  }
  for (const field of ["workspace_key", "workspace_name", "worktree_key", "is_root", "is_plain_folder"]) {
    invalid.push(["directory bad optional " + field, { v: 1, type: "directory_snapshot", entries: [{ ...directoryEntry(), [field]: 42 }], ts }]);
  }
  for (const [label, frame] of invalid) {
    const ws = sockets(), timers = new FakeTimers(), delivered: AdapterEvent[] = [], cursors: number[] = [];
    const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers,
      persistHost: async (next) => { cursors.push(next.last_seq); },
    });
    adapter.subscribe((event) => { if (event.type !== "state") delivered.push(event); });
    adapter.connect(); const socket = ws.all[0]!; socket.open();
    socket.message(await remoteFrame(frame as unknown as HostEnvelope, 1));
    assert.equal(await socket.closed.promise, 1011, label);
    assert.deepEqual(delivered, [], label); assert.deepEqual(cursors, [], label);
    assert.deepEqual(socket.json(), [], label); assert.equal(adapter.hostRecord.last_seq, 0, label);
    timers.advance(1000);
    assert.equal(new URL(ws.urls[1]!).searchParams.get("after_seq"), "0", label);
    adapter.disconnect();
  }
});

test("malformed local host fields close without conversation ACK and restore claims on reconnect", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), delivered: AdapterEvent[] = [];
  const adapter = new LocalDaemonHostAdapter("pc", { socketFactory: ws.factory, timers });
  adapter.ownConversation("conv-1");
  adapter.subscribe((event) => { if (event.type !== "state") delivered.push(event); });
  adapter.connect(); const socket = ws.all[0]!; socket.open();
  socket.message({ ...reply(), text: null });
  await socket.closed.promise;
  assert.deepEqual(delivered, []);
  assert.deepEqual(socket.json(), [{ type: "claim", conv_id: "conv-1" }]);
  timers.advance(1000); ws.all[1]!.open();
  assert.deepEqual(ws.all[1]!.json(), [{ type: "claim", conv_id: "conv-1" }]);
  adapter.disconnect();
});

test("valid directory metadata and global turn events retain Go fields and empty conversation IDs", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), delivered: AdapterEvent[] = [];
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers });
  adapter.subscribe((event) => { if (event.type !== "state") delivered.push(event); });
  adapter.connect(); ws.all[0]!.open();
  const snapshot: HostEnvelope = { v: 1, type: "directory_snapshot", entries: [{ ...directoryEntry(), workspace_key: "repo", workspace_name: "Repo", worktree_key: "tree", is_root: true, is_plain_folder: false }], ts };
  const global: HostEnvelope = { v: 1, type: "turn_status", event_id: "global-turn", conv_id: "", session_reply_id: "session-1", status: "turn_idle", ts };
  ws.all[0]!.message(await remoteFrame(snapshot, 1));
  ws.all[0]!.message(await remoteFrame(global, 2));
  await ws.all[0]!.waitForSend(ackAt(2));
  assert.deepEqual(delivered, [{ ...snapshot, fromFlush: true, relaySeq: 1 }, { ...global, fromFlush: true, relaySeq: 2 }]);
  adapter.disconnect();
});

test("remote duplicate durable envelopes ACK without redelivery and malformed ciphertext cannot advance", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(host({ last_seq: 4 }), { socketFactory: ws.factory, timers });
  let replies = 0;
  adapter.subscribe((event) => { if (event.type === "reply") replies++; });
  adapter.connect(); ws.all[0]!.open();
  ws.all[0]!.message(await remoteFrame(reply(), 4));
  await ws.all[0]!.waitForSend(ackAt(4));
  assert.equal(replies, 0);
  ws.all[0]!.message({ type: "envelope", seq: 5, envelope_id: "wire-5", ciphertext: "invalid" });
  await ws.all[0]!.closed.promise;
  assert.equal(adapter.hostRecord.last_seq, 4);
  assert.deepEqual(ws.all[0]!.json(), [{ type: "ack", up_to_seq: 4 }]);
  adapter.disconnect();
});

test("remote retries exponentially and revocation stops reconnect, durably marks host and emits revoked", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers(), persisted: HostRecord[] = [];
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers, retryInitialMs: 100, retryMaxMs: 400,
    persistHost: async (next) => { persisted.push(next); },
  });
  adapter.connect(); ws.all[0]!.open(); ws.all[0]!.serverClose(1006);
  timers.advance(99); assert.equal(ws.all.length, 1);
  timers.advance(1); assert.equal(ws.all.length, 2);
  ws.all[1]!.serverClose(1006);
  timers.advance(199); assert.equal(ws.all.length, 2);
  timers.advance(1); assert.equal(ws.all.length, 3);
  ws.all[2]!.serverClose(1006); timers.advance(400); assert.equal(ws.all.length, 4);
  ws.all[3]!.open();
  const revoked = nextEvent(adapter, "revoked");
  ws.all[3]!.serverClose(4001); await revoked;
  assert.equal(persisted.at(-1)!.status, "revoked");
  assert.equal(adapter.hostRecord.status, "revoked");
  timers.advance(100000); adapter.connect();
  assert.equal(ws.all.length, 4); assert.equal(timers.pending.size, 0);
});

test("revocation remains visible and stops reconnect when its storage write fails", { timeout: 5000 }, async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new RemoteRelayHostAdapter(host(), { socketFactory: ws.factory, timers,
    persistHost: async () => { throw new Error("storage failed"); },
  });
  adapter.connect(); ws.all[0]!.open();
  const revoked = nextEvent(adapter, "revoked");
  ws.all[0]!.serverClose(4001); await revoked;
  assert.equal(adapter.hostRecord.status, "revoked");
  timers.advance(100000); adapter.connect();
  assert.equal(ws.all.length, 1); assert.equal(timers.pending.size, 0);
});

const pairInfo = "ws-remote-pair-v1/client-blob";
const replyInfo = "ws-remote-pair-v1/host-reply";
function pairingURI(): string {
  return "ws-pair://v1?relay=" + encodeURIComponent("wss://relay.example/prefix") + "&host=host-1&pk=" + encodeBase64URL(hostKeys.publicKey) + "&code=pair-code&name=PC";
}
async function pairingReply(clientBlob: string): Promise<string> {
  const wrapper = JSON.parse(new TextDecoder().decode(decodeBase64URL(clientBlob))) as { eph_pub: string; ct: string };
  const key = await deriveSharedKey(hostKeys.privateKey, decodeBase64URL(wrapper.eph_pub), "host-1:pair-code", pairInfo);
  const client = JSON.parse(new TextDecoder().decode(openWire(key, wrapper.ct, new TextEncoder().encode(pairInfo + ":host-1:pair-code")))) as { device_pub: string; nonce: string };
  const salt = "host-1:pair-code:" + client.nonce;
  const replyKey = await deriveSharedKey(hostKeys.privateKey, decodeBase64URL(client.device_pub), salt, replyInfo);
  return sealWire(replyKey, new Uint8Array(24).fill(5), new TextEncoder().encode(JSON.stringify({
    v: 1, host_id: "host-1", host_name: "Paired PC", slot_id: "dev-1", slot_token: host().slot_token,
  })), new TextEncoder().encode(replyInfo + ":" + salt));
}

test("pairing redeems one encrypted client blob then CORS polls with bearer ticket and decrypts reply", { timeout: 5000 }, async () => {
  const timers = new FakeTimers(), calls: { url: string; init: RequestInit }[] = [];
  let blob = "", polls = 0;
  const promise = redeemPairingURI(pairingURI(), { deviceLabel: "Phone", timers, pollIntervalMs: 50, now: () => ts,
    fetch: async (url, init = {}) => {
      calls.push({ url: String(url), init });
      if (init.method === "POST") {
        const body = JSON.parse(String(init.body)) as { pairing_code: string; client_blob: string };
        assert.equal(body.pairing_code, "pair-code"); blob = body.client_blob;
        assert.equal(blob.includes("Phone"), false);
        return Response.json({ status: "pending", redeem_ticket: "ticket-secret" }, { status: 202 });
      }
      polls++;
      return Response.json(polls === 1 ? { status: "pending" } : { status: "approved", slot_id: "dev-1", host_reply_blob: await pairingReply(blob) });
    },
  });
  await timers.scheduled(50);
  timers.advance(50);
  const record = await promise;
  assert.equal(record.host_id, "host-1"); assert.equal(record.host_name, "Paired PC");
  assert.equal(record.slot_token, host().slot_token); assert.equal(record.last_seq, 0);
  assert.equal(record.status, "paired"); assert.equal(record.paired_at, ts);
  assert.equal(record.relay_url, "wss://relay.example/prefix");
  assert.equal(generateX25519KeyPair(decodeBase64URL(record.device_private_key!)).publicKey.toString(), decodeBase64URL(record.device_public_key!).toString());
  assert.equal(calls.length, 3);
  assert.equal(calls[0]!.url, "https://relay.example/prefix/v1/hosts/host-1/pair/redeem");
  for (const call of calls) {
    assert.equal(call.init.mode, "cors"); assert.equal(call.init.credentials, "omit");
    assert.equal(call.init.cache, "no-store"); assert.equal(call.url.includes("ticket-secret"), false);
  }
  for (const call of calls.slice(1)) {
    assert.equal(new URL(call.url).searchParams.get("code"), "pair-code");
    assert.equal(new Headers(call.init.headers).get("Authorization"), "Bearer ticket-secret");
  }
  assert.equal(timers.pending.size, 0);
});

test("pairing cancellation stops pending polling and releases both timers", { timeout: 5000 }, async () => {
  const timers = new FakeTimers(), controller = new AbortController();
  let calls = 0;
  const pairing = redeemPairingURI(pairingURI(), { deviceLabel: "Phone", timers, signal: controller.signal, pollIntervalMs: 50,
    fetch: async () => Response.json(++calls === 1 ? { status: "pending", redeem_ticket: "ticket" } : { status: "pending" }),
  });
  const rejected = assert.rejects(pairing, { name: "AbortError" });
  await timers.scheduled(50); controller.abort(); await rejected;
  timers.advance(300000);
  assert.equal(calls, 2); assert.equal(timers.pending.size, 0);
});

test("pairing timeout aborts an in-flight browser request", { timeout: 5000 }, async () => {
  const timers = new FakeTimers(), entered = deferred();
  const pairing = redeemPairingURI(pairingURI(), { deviceLabel: "Phone", timers, timeoutMs: 100,
    fetch: async (_url, init) => new Promise<Response>((_resolve, reject) => {
      entered.resolve(); init!.signal!.addEventListener("abort", () => reject(init!.signal!.reason), { once: true });
    }),
  });
  const rejected = assert.rejects(pairing, { name: "TimeoutError" });
  await entered.promise; timers.advance(100); await rejected;
  assert.equal(timers.pending.size, 0);
});

test("pairing refusal and relay errors never reflect secret diagnostics", { timeout: 5000 }, async () => {
  const api = new LocalRemoteAPI({ fetch: async () => Response.json({ error: { code: "unauthorized", message: "token-secret" } }, { status: 401 }) });
  await assert.rejects(api.serveStatus(), (error: unknown) => error instanceof RemoteRequestError && error.code === "unauthorized" && !String(error).includes("token-secret"));
  await assert.rejects(redeemPairingURI(pairingURI(), { deviceLabel: "Phone",
    fetch: async () => Response.json({ error: { code: "multiple_accounts_select", message: "relay-secret-body", detail: { accounts: [{ id: "acc-1", name: "Evil" }] } } }, { status: 409 }),
  }), (error: unknown) => error instanceof RemoteRequestError
    && error.code === "multiple_accounts_select"
    && !String(error).includes("relay-secret-body")
    && error.serverMessage === undefined
    && error.accounts === undefined);
  await assert.rejects(redeemPairingURI(pairingURI(), { deviceLabel: "Phone",
    fetch: async () => Response.json({ error: "expired" }, { status: 410 }),
  }), (error: unknown) => error instanceof RemoteRequestError && error.code === "expired" && error.serverMessage === undefined && error.accounts === undefined);
});

test("trusted local errors retain bounded serverMessage and validated multiple_accounts_select accounts without altering String(error)", { timeout: 5000 }, async () => {
  const longMessage = "  first line\n\tsecond line " + "x".repeat(300);
  const api = new LocalRemoteAPI({ fetch: async () => Response.json({
    error: {
      code: "multiple_accounts_select",
      message: longMessage,
      detail: {
        accounts: [
          { id: "acc-1", name: "Work" },
          { id: "   ", name: "Blank ID" },
          { id: "acc-2", name: "Personal" },
          { id: 42, name: "Bad ID" },
          null,
        ],
      },
    },
  }, { status: 409 }) });
  await assert.rejects(api.teardownCFWorker(), (error: unknown) => {
    assert.ok(error instanceof RemoteRequestError);
    assert.equal(error.status, 409);
    assert.equal(error.code, "multiple_accounts_select");
    assert.equal(String(error), "RemoteRequestError: Remote request failed (HTTP 409)");
    assert.equal(error.serverMessage?.length, 240);
    assert.ok(error.serverMessage?.startsWith("first line second line "));
    assert.deepEqual(error.accounts, [{ id: "acc-1", name: "Work" }, { id: "acc-2", name: "Personal" }]);
    return true;
  });
  const other = new LocalRemoteAPI({ fetch: async () => Response.json({
    error: { code: "teardown_failed", message: "token-secret", detail: { accounts: [{ id: "acc-1", name: "Ignored" }] } },
  }, { status: 502 }) });
  await assert.rejects(other.teardownCFWorker(), (error: unknown) => {
    assert.ok(error instanceof RemoteRequestError);
    assert.equal(error.code, "teardown_failed");
    assert.equal(String(error).includes("token-secret"), false);
    assert.equal(error.serverMessage, "token-secret");
    assert.equal(error.accounts, undefined);
    return true;
  });
});

test("pairing root relay URLs use one slash for the real CORS route", async () => {
  for (const relay of ["http://127.0.0.1:12345", "http://127.0.0.1:12345/", "https://relay.example/"]) {
    const uri = pairingURI().replace(encodeURIComponent("wss://relay.example/prefix"), encodeURIComponent(relay));
    await assert.rejects(redeemPairingURI(uri, { deviceLabel: "Phone", fetch: async (url) => {
      assert.equal(new URL(String(url)).pathname, "/v1/hosts/host-1/pair/redeem");
      throw new Error("CORS route reached");
    } }), /CORS route reached/);
  }
});


test("PWA origin update sends custom and reset values and preserves 400 errors", async () => {
  const signal = new AbortController().signal;
  const calls: { url: string; init: RequestInit }[] = [];
  const status = { pwa_origin: "https://example.com/remote/" };
  const api = new LocalRemoteAPI({ baseURL: "http://127.0.0.1:8080", fetch: async (url, init) => {
    calls.push({ url: String(url), init: init! });
    return Response.json(calls.length === 3 ? { error: { code: "invalid_pwa_origin" } } : status,
      { status: calls.length === 3 ? 400 : 200 });
  } });
  for (const pwa_origin of ["https://example.com/remote/", ""]) {
    assert.deepEqual(await api.updatePWAOrigin(pwa_origin, signal), status);
    const call = calls.at(-1)!;
    assert.equal(call.url, "http://127.0.0.1:8080/api/remote/serve/pwa-origin");
    assert.equal(call.init.method, "PUT");
    assert.equal(call.init.signal, signal);
    assert.deepEqual(JSON.parse(String(call.init.body)), { pwa_origin });
  }
  await assert.rejects(api.updatePWAOrigin("bad"), (error: unknown) =>
    error instanceof RemoteRequestError && error.status === 400 && error.code === "invalid_pwa_origin");
});

test("relay gap requires a stale nonzero cursor", async () => {
  for (const [after, earliest, expected] of [[0, 10, false], [4, 5, false], [4, 3, false], [4, 6, true]] as const) {
    const ws = sockets(), done = deferred(), events: AdapterEvent[] = [];
    const adapter = new RemoteRelayHostAdapter({ ...host(), last_seq: after }, { socketFactory: ws.factory, timers: new FakeTimers() });
    adapter.subscribe((event) => { events.push(event); if (event.type === "flush_complete") done.resolve(); });
    adapter.connect(); const socket = ws.all[0]!; socket.open();
    socket.message({ type: "gap_detected", earliest_seq: earliest });
    socket.message({ type: "flush_complete", head_seq: earliest });
    await done.promise;
    assert.equal(events.some((event) => event.type === "gap_detected"), expected);
    adapter.disconnect();
  }
});

test("local directory accepts legacy entries and preserves optional tree metadata", async () => {
  const ws = sockets(), timers = new FakeTimers();
  const adapter = new LocalDaemonHostAdapter("desk", { socketFactory: ws.factory, timers });
  const received = nextEvent(adapter, "directory_snapshot");
  adapter.connect(); ws.all[0]!.open();
  const entries = [directoryEntry(), { ...directoryEntry(), session_reply_id: "tree", workspace_key: "repo",
    workspace_name: "Repo", worktree_key: "tree", is_root: false, is_plain_folder: true }];
  ws.all[0]!.message({ v: 1, type: "directory_snapshot", entries, ts });
  assert.deepEqual((await received as { entries: SessionDirectoryEntry[] }).entries, entries);
  adapter.disconnect();
});
