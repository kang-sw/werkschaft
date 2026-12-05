import assert from "node:assert/strict";
import test from "node:test";
import { RemoteRelayHostAdapter } from "./adapters.ts";
import { FakeTimers, sockets } from "./recovery-fixtures.test.ts";
import { watchConnectionRecovery } from "./recovery.ts";
import type { HostRecord } from "./types.ts";
const host: HostRecord = {host_id:"pc", host_name:"PC", relay_url:"https://relay.example", is_local:false, status:"paired", last_seq:0, updated_at:"", slot_id:"s", slot_token:"token", device_private_key:"key", host_public_key:"key"};
for (const event of ["visibilitychange", "pageshow", "online", "focus"]) test(`${event} probes a half-open socket then reconnects immediately`, () => {
  const timers = new FakeTimers(), ws = sockets();
  const adapter = new RemoteRelayHostAdapter(host, {timers, socketFactory:ws.factory});
  adapter.connect(); ws.all[0]!.open();
  const doc = Object.assign(new EventTarget(), {visibilityState:"visible" as DocumentVisibilityState});
  const win = new EventTarget();
  const stop = watchConnectionRecovery(doc, win, () => adapter.probeOrReconnect(), timers);
  (event === "visibilitychange" ? doc : win).dispatchEvent(new Event(event));
  timers.advance(299); assert.equal(ws.all[0]!.sent.length, 0);
  timers.advance(1); assert.equal(ws.all[0]!.sent.at(-1), "ping");
  timers.advance(2499); assert.equal(ws.all.length, 1);
  timers.advance(1); assert.equal(ws.all.length, 2); assert.equal(ws.all[0]!.readyState, 3);
  stop(); adapter.disconnect(); assert.equal(timers.pending.size,0);
});
test("pong preserves socket; retry clears backoff; revoked is untouched", () => {
  const timers = new FakeTimers(), ws = sockets();
  const adapter = new RemoteRelayHostAdapter(host, {timers, socketFactory:ws.factory});
  adapter.connect(); ws.all[0]!.open(); adapter.probeOrReconnect(); ws.all[0]!.message("pong");
  timers.advance(2500); assert.equal(ws.all.length,1);
  ws.all[0]!.serverClose(1006); adapter.reconnectNow(); assert.equal(ws.all.length,2);
  timers.advance(1000); assert.equal(ws.all.length,2);
  ws.all[1]!.serverClose(1006); timers.advance(999); assert.equal(ws.all.length,2);
  timers.advance(1); assert.equal(ws.all.length,3);
  ws.all[2]!.serverClose(4001); adapter.reconnectNow(); adapter.probeOrReconnect();
  timers.advance(30000); assert.equal(ws.all.length,3);
  const revoked = new RemoteRelayHostAdapter({...host,status:"revoked"},{timers,socketFactory:ws.factory});
  revoked.reconnectNow(); revoked.probeOrReconnect(); assert.equal(ws.all.length,3);
});

test("resume burst debounces and teardown cancels pending probe", () => {
  const timers = new FakeTimers(); let probes = 0;
  const doc = Object.assign(new EventTarget(), {visibilityState:"hidden" as DocumentVisibilityState});
  const win = new EventTarget(); const stop = watchConnectionRecovery(doc, win, () => probes++, timers);
  doc.dispatchEvent(new Event("visibilitychange")); timers.advance(300); assert.equal(probes,0);
  win.dispatchEvent(new Event("focus")); timers.advance(100); win.dispatchEvent(new Event("online"));
  timers.advance(299); assert.equal(probes,0); timers.advance(1); assert.equal(probes,1);
  win.dispatchEvent(new Event("pageshow")); stop(); timers.advance(300); assert.equal(probes,1);
  win.dispatchEvent(new Event("focus")); timers.advance(300); assert.equal(probes,1);
});
