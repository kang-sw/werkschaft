import assert from "node:assert/strict";
import test from "node:test";
import { RemoteChatBroker } from "./broker.ts";
import { FakeClock, MockAdapter, fixture } from "./broker-fixture.test.ts";

for (const mode of ["auto", "unlimited"] as const) {
  for (const recovery of ["complete", "disconnect", "replace", "restart"] as const) {
    test(`${mode} pending replay recovers on ${recovery}`, async t => {
      const f = await fixture(); t.after(() => f.broker.close());
      if (mode === "auto") await f.broker.setAutoFlush(f.room.conv_id, true);
      else await f.broker.setUnlimitedHops(f.room.conv_id, true);
      await f.remote.emit({ type: "state", state: "connected" });
      await f.reply("missed", "c", "missed body", true);
      if (recovery === "restart") {
        f.broker.close();
        const clock = new FakeClock();
        const broker = new RemoteChatBroker({ store: f.store, clock }); t.after(() => broker.close());
        await broker.ready; await broker.addAdapter(f.local);
        await f.local.emit({ v: 1, type: "directory_snapshot", entries: [...f.local.directory.values()], ts: new Date(clock.now()).toISOString() });
        await clock.advance(1500, broker);
      } else {
        if (recovery === "complete") await f.remote.emit({ type: "flush_complete", headSeq: 1 });
        if (recovery === "disconnect") await f.remote.emit({ type: "state", state: "reconnecting" });
        if (recovery === "replace") {
          f.remote.connect();
          await f.broker.addAdapter(new MockAdapter("remote", false));
          assert.equal(f.remote.connected, false); assert.equal(f.remote.observers.size, 0);
        }
        await f.clock.advance(1500, f.broker);
      }
      assert.equal(f.local.messages().length, 2);
      assert.deepEqual((await f.store.getConversation(f.room.conv_id))?.pending_flush_event_ids, []);
      assert.equal((await f.store.getConversation(f.room.conv_id))?.hop_count, 1);
    });
  }
}
