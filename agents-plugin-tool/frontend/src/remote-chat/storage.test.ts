import assert from "node:assert/strict";
import { test } from "node:test";

import { contactKey, exportZeroSecretBackup, importZeroSecretBackup, IndexedDBStore, MemoryStore } from "./storage.ts";
import type { ChatMessage, ContactSession, ConversationRecord, HostRecord, VapidKeyRecord, ZeroSecretBackupV1 } from "./types.ts";

const earlier = "2026-12-01T00:00:00.000Z";
const later = "2026-12-02T00:00:00.000Z";
function host(id = "host-one", patch: Partial<HostRecord> = {}): HostRecord {
  return { host_id: id, host_name: "Work PC", relay_url: "https://relay.example", is_local: false, status: "paired", last_seq: 7,
    host_public_key: "HOST_PUBLIC", device_public_key: "DEVICE_PUBLIC", device_private_key: "DEVICE_PRIVATE", slot_id: "slot-one", slot_token: "SLOT_SECRET", updated_at: earlier, paired_at: earlier, ...patch };
}
function contact(id = "session-one", hostID = "host-one"): ContactSession {
  return { host_id: hostID, session_reply_id: id, session_label: "Agent", dir_name: "project", branch_name: "topic", harness: "codex", hosted: true,
    binding_mode: "remote_bound", delivery_mode: "auto-wake", turn_state: "idle", status: "running", updated_at: earlier };
}
function room(id = "room-one", patch: Partial<ConversationRecord> = {}): ConversationRecord {
  return { conv_id: id, conv_kind: "group", room_title: "Team", members: [{ host_id: "host-one", session_reply_id: "session-one", muted: false }],
    hop_count: 2, hop_budget: 4, hop_paused: false, muted: false, auto_flush: true, pending_flush_event_ids: ["pending-event"], created_at: earlier, updated_at: earlier, ...patch };
}
function message(id = "event-one", patch: Partial<ChatMessage> = {}): ChatMessage {
  return { event_id: id, conv_id: "room-one", role: "agent", text: "Hello", host_id: "host-one", session_reply_id: "session-one", ts: earlier, updated_at: earlier,
    receipts: [{ host_id: "host-one", session_reply_id: "session-one", status: "delivered_to_mailbox", reason: "accepted", updated_at: earlier }],
    fromFlush: false, forwarded_event_ids: ["source-event"], ...patch };
}
function vapid(): VapidKeyRecord {
  return { id: "device", vapid_public_key: "VAPID_PUBLIC", vapid_private_jwk: { kty: "EC", crv: "P-256", x: "X", y: "Y", d: "VAPID_PRIVATE" }, created_at: earlier };
}
async function populate(store = new MemoryStore()): Promise<MemoryStore> {
  await store.putHost(host());
  await store.putContact(contact());
  await store.putConversation(room());
  await store.putMessage(message());
  await store.markSeen("event-one");
  await store.putVapidKey(vapid());
  return store;
}

test("MemoryStore CRUD returns isolated clones at every nested level", async () => {
  const store = new MemoryStore();
  assert.equal(await store.getHost("missing"), undefined);
  assert.equal(await store.getConversation("missing"), undefined);
  assert.equal(await store.getMessage("missing"), undefined);
  assert.equal(await store.getVapidKey(), undefined);
  const originalHost = host();
  const originalContact = contact();
  const originalRoom = room();
  const originalMessage = message();
  const originalVapid = vapid();
  await store.putHost(originalHost);
  await store.putContact(originalContact);
  await store.putConversation(originalRoom);
  await store.putMessage(originalMessage);
  await store.putVapidKey(originalVapid);
  originalHost.slot_token = "changed";
  originalContact.session_label = "changed";
  originalRoom.members[0]!.muted = true;
  originalRoom.pending_flush_event_ids.push("changed");
  originalMessage.receipts[0]!.reason = "changed";
  originalMessage.forwarded_event_ids!.push("changed");
  originalVapid.vapid_private_jwk.d = "changed";
  assert.deepEqual(await store.getHost("host-one"), host());
  assert.deepEqual(await store.listContacts(), [contact()]);
  assert.deepEqual(await store.getConversation("room-one"), room());
  assert.deepEqual(await store.getMessage("event-one"), message());
  assert.deepEqual(await store.getVapidKey(), vapid());
  const readHost = (await store.getHost("host-one"))!;
  const readRoom = (await store.getConversation("room-one"))!;
  const readMessage = (await store.getMessage("event-one"))!;
  const readVapid = (await store.getVapidKey())!;
  readHost.slot_token = "changed";
  readRoom.members[0]!.muted = true;
  readMessage.receipts[0]!.reason = "changed";
  readVapid.vapid_private_jwk.d = "changed";
  (await store.listHosts())[0]!.host_name = "changed";
  (await store.listContacts())[0]!.dir_name = "changed";
  (await store.listConversations())[0]!.members.pop();
  (await store.listMessages())[0]!.receipts.pop();
  assert.deepEqual(await store.listHosts(), [host()]);
  assert.deepEqual(await store.listContacts(), [contact()]);
  assert.deepEqual(await store.listConversations(), [room()]);
  assert.deepEqual(await store.listMessages(), [message()]);
  assert.deepEqual(await store.getVapidKey(), vapid());
  await store.putHost(host("host-one", { host_name: "Renamed" }));
  await store.putContact({ ...contact(), session_label: "Renamed" });
  await store.putConversation(room("room-one", { room_title: "Renamed" }));
  await store.putMessage(message("event-one", { text: "Updated" }));
  assert.equal((await store.listHosts()).length, 1);
  assert.equal((await store.getHost("host-one"))!.host_name, "Renamed");
  assert.equal((await store.listContacts())[0]!.session_label, "Renamed");
  assert.equal((await store.getConversation("room-one"))!.room_title, "Renamed");
  assert.equal((await store.getMessage("event-one"))!.text, "Updated");
  await store.deleteHost("host-one");
  await store.deleteContact("host-one", "session-one");
  await store.deleteConversation("room-one");
  await store.deleteMessage("event-one");
  assert.deepEqual(await store.listHosts(), []);
  assert.deepEqual(await store.listContacts(), []);
  assert.deepEqual(await store.listConversations(), []);
  assert.deepEqual(await store.listMessages(), []);
  store.close();
});

test("contacts are keyed by both identities without delimiter collisions; messages sort deterministically", async () => {
  const store = new MemoryStore();
  assert.notEqual(contactKey("a:b", "c"), contactKey("a", "b:c"));
  const contacts = [contact("same", "host-one"), contact("same", "host-two"), contact("b:c", "a"), contact("c", "a:b")];
  for (const row of contacts) await store.putContact(row);
  assert.equal((await store.listContacts()).length, 4);
  assert.deepEqual(await store.listContacts("host-two"), [contacts[1]]);
  await store.deleteContact("host-one", "same");
  assert.deepEqual(await store.listContacts("host-one"), []);
  assert.deepEqual(await store.listContacts("host-two"), [contacts[1]]);
  await store.putMessage(message("z", { ts: later }));
  await store.putMessage(message("b", { ts: earlier }));
  await store.putMessage(message("a", { ts: earlier }));
  await store.putMessage(message("other", { conv_id: "other-room", ts: later }));
  assert.deepEqual((await store.listMessages("room-one")).map((m) => m.event_id), ["a", "b", "z"]);
  assert.equal((await store.listMessages()).length, 4);
});

test("commitEvent atomically records timeline, room and replay marker once across concurrent callers", async () => {
  const store = new MemoryStore();
  const first = message();
  const conversation = room();
  const outcomes = await Promise.all([
    store.commitEvent(first.event_id, { message: first, conversation }),
    store.commitEvent(first.event_id, { message: message("event-one", { text: "Replay" }), conversation: room("room-one", { room_title: "Replay" }) }),
  ]);
  assert.deepEqual(outcomes, [true, false]);
  first.receipts[0]!.reason = "mutated";
  conversation.members.pop();
  assert.deepEqual(await store.getMessage("event-one"), message());
  assert.deepEqual(await store.getConversation("room-one"), room());
  assert.equal(await store.hasSeen("event-one"), true);
  assert.deepEqual(await store.listSeenEvents(), ["event-one"]);
  assert.equal(await store.commitEvent("marker-only", {}), true);
  assert.equal(await store.commitEvent("marker-only", {}), false);
  await store.markSeen("marker-only");
  const seen = await store.listSeenEvents();
  seen.push("external");
  assert.equal(await store.hasSeen("external"), false);
  assert.equal(await store.hasSeen("absent"), false);
});

test("failed event cloning leaves no partial timeline or replay changes", async () => {
  const store = new MemoryStore();
  const invalid = Object.assign(room(), { cannotClone: () => undefined });
  await assert.rejects(store.commitEvent("event-one", { message: message(), conversation: invalid }));
  assert.equal(await store.getMessage("event-one"), undefined);
  assert.equal(await store.getConversation("room-one"), undefined);
  assert.equal(await store.hasSeen("event-one"), false);
  assert.equal(await store.commitEvent("event-one", { message: message(), conversation: room() }), true);
});

test("zero-secret backup allowlists every record and nested member and receipt", async () => {
  const store = await populate();
  const credentials = { slot_token: "INJECTED_SLOT", device_private_key: "INJECTED_PRIVATE", device_public_key: "INJECTED_PUBLIC", vapid_private_jwk: { d: "INJECTED_VAPID" } };
  await store.putHost(Object.assign(host(), credentials, { unexpected: credentials }));
  await store.putContact(Object.assign(contact(), credentials, { unexpected: credentials }));
  const conversation = Object.assign(room(), credentials, { unexpected: credentials });
  Object.assign(conversation.members[0]!, credentials, { unexpected: credentials });
  await store.putConversation(conversation);
  const row = Object.assign(message(), credentials, { unexpected: credentials });
  Object.assign(row.receipts[0]!, credentials, { unexpected: credentials });
  await store.putMessage(row);
  const backup = await exportZeroSecretBackup(store, new Date(later));
  const json = JSON.stringify(backup);
  for (const key of ["slot_token", "device_private_key", "device_public_key", "vapid_private_jwk", "host_public_key", "unexpected"]) assert.equal(json.includes(`"${key}"`), false, key);
  for (const secret of ["SLOT_SECRET", "DEVICE_PRIVATE", "DEVICE_PUBLIC", "VAPID_PRIVATE", "INJECTED_"]) assert.equal(json.includes(secret), false, secret);
  assert.equal(backup.v, 1);
  assert.equal(backup.exported_at, later);
  assert.deepEqual(Object.keys(backup).sort(), ["v", "exported_at", "hosts", "contacts", "conversations", "messages", "seen_events"].sort());
  assert.deepEqual(backup.hosts, [{ host_id: "host-one", host_name: "Work PC", relay_url: "https://relay.example", is_local: false, updated_at: earlier }]);
  assert.deepEqual(backup.contacts, [contact()]);
  assert.deepEqual(backup.conversations, [room()]);
  assert.deepEqual(backup.messages, [message()]);
  backup.conversations[0]!.members.pop();
  backup.messages[0]!.receipts.pop();
  assert.deepEqual(await store.getConversation("room-one"), conversation);
  assert.deepEqual(await store.getMessage("event-one"), row);
});

test("additive import preserves paired credentials, local preferences, newer messages and device VAPID", async () => {
  const source = await populate();
  await source.putHost(host("new-host", { is_local: true }));
  await source.putContact(contact("new-session", "new-host"));
  await source.putConversation(room("new-room"));
  await source.putMessage(message("new-event", { conv_id: "new-room" }));
  await source.putMessage(message("updated-event", { text: "Newer imported edit", updated_at: later }));
  await source.markSeen("non-message-event");
  const backup = await exportZeroSecretBackup(source, new Date(later));
  const target = await populate();
  const localHost = host("host-one", { slot_token: "LOCAL_TOKEN", device_private_key: "LOCAL_PRIVATE", last_seq: 99, host_name: "Local name" });
  const localRoom = room("room-one", { muted: true, auto_flush: false, hop_count: 4, hop_paused: true, pending_flush_event_ids: ["local-pending"], room_title: "Local room" });
  const localMessage = message("event-one", { text: "Newer local message", updated_at: later });
  const localContact = { ...contact(), session_label: "Local label" };
  await target.putHost(localHost);
  await target.putContact(localContact);
  await target.putConversation(localRoom);
  await target.putMessage(localMessage);
  await target.putMessage(message("updated-event", { text: "Old local edit" }));
  await target.putMessage(message("local-only-event"));
  await target.markSeen("local-marker");
  const localVapid = vapid();
  localVapid.vapid_private_jwk.d = "LOCAL_VAPID";
  await target.putVapidKey(localVapid);
  await importZeroSecretBackup(target, backup);
  assert.deepEqual(await target.getHost("host-one"), localHost);
  assert.deepEqual((await target.listContacts("host-one"))[0], localContact);
  assert.deepEqual(await target.getConversation("room-one"), localRoom);
  assert.deepEqual(await target.getMessage("event-one"), localMessage);
  assert.equal((await target.getMessage("updated-event"))!.text, "Newer imported edit");
  assert.ok(await target.getMessage("local-only-event"));
  assert.ok(await target.getMessage("new-event"));
  assert.deepEqual(await target.getVapidKey(), localVapid);
  assert.deepEqual(await target.getHost("new-host"), { host_id: "new-host", host_name: "Work PC", relay_url: "https://relay.example", is_local: false, status: "unpaired", last_seq: 0, updated_at: earlier });
  assert.deepEqual(await target.getConversation("new-room"), room("new-room", { hop_paused: true, pending_flush_event_ids: [] }));
  assert.deepEqual(await target.listContacts("new-host"), [contact("new-session", "new-host")]);
  assert.equal(await target.hasSeen("new-event"), true);
  assert.equal(await target.hasSeen("non-message-event"), true);
  assert.equal(await target.hasSeen("local-marker"), true);
  const messagesBefore = await target.listMessages();
  const roomsBefore = await target.listConversations();
  await importZeroSecretBackup(target, backup);
  assert.deepEqual(await target.listMessages(), messagesBefore);
  assert.deepEqual(await target.listConversations(), roomsBefore);
  assert.equal((await target.listMessages()).filter((m) => m.event_id === "new-event").length, 1);
});

test("fresh import never restores trust or resumes pending flush work", async () => {
  const source = await populate();
  const backup = await exportZeroSecretBackup(source, new Date(later));
  Object.assign(backup.hosts[0]!, host());
  const target = new MemoryStore();
  await importZeroSecretBackup(target, backup);
  const imported = (await target.getHost("host-one"))!;
  assert.equal(imported.status, "unpaired");
  assert.equal(imported.is_local, false);
  assert.equal(imported.last_seq, 0);
  for (const key of ["slot_token", "slot_id", "device_private_key", "device_public_key", "host_public_key", "paired_at"]) assert.equal(key in imported, false, key);
  assert.equal(await target.getVapidKey(), undefined);
  const importedRoom = (await target.getConversation("room-one"))!;
  assert.equal(importedRoom.hop_paused, true);
  assert.deepEqual(importedRoom.pending_flush_event_ids, []);
  assert.equal(await target.hasSeen("event-one"), true);
  assert.equal(await target.commitEvent("event-one", { message: message("event-one", { text: "replayed and forwarded" }) }), false);
  assert.equal((await target.getMessage("event-one"))!.text, "Hello");
});

test("backup schema rejection occurs before mutation", async () => {
  const backup = await exportZeroSecretBackup(await populate());
  for (const invalid of [{ ...backup, v: 2 }, ...["hosts", "contacts", "conversations", "messages", "seen_events"].map((key) => ({ ...backup, [key]: null }))]) {
    const target = new MemoryStore();
    await assert.rejects(importZeroSecretBackup(target, invalid as unknown as ZeroSecretBackupV1));
    assert.deepEqual(await target.listHosts(), []);
    assert.deepEqual(await target.listMessages(), []);
  }
});

// Only the IndexedDB subset used by IndexedDBStore: queued request events,
// serialized transactions, structured clones, key paths/indexes, and rollback.
// This is a deterministic storage fixture, not a browser conformance polyfill.
type TestRow = Record<string, unknown>;
type TestTable = {
  keyPath?: string | string[];
  indexes: Map<string, string>;
  rows: Map<string, { key: unknown; value: unknown }>;
};
type TestRequest = { result?: unknown; error?: Error; onsuccess?: () => void };
type TestTransaction = {
  error?: Error;
  oncomplete?: () => void;
  onabort?: () => void;
  onerror?: () => void;
  objectStore: (name: string) => unknown;
};

function indexedDBFixture(): { factory: IDBFactory; failNextPut: (table: string) => void } {
  const tables = new Map<string, TestTable>();
  const transactions: Array<() => void> = [];
  let active = false;
  let failTable: string | undefined;
  const startNext = (): void => {
    if (active || transactions.length === 0) return;
    active = true;
    queueMicrotask(transactions.shift()!);
  };
  const transaction = (names: string | string[], mode: string): TestTransaction => {
    const scope = typeof names === "string" ? [names] : names;
    let working: Map<string, TestTable>;
    const pending: Array<() => void> = [];
    const tx: TestTransaction = {
      objectStore(name) {
        assert.ok(scope.includes(name), "object store must belong to transaction scope");
        const enqueue = (operation: () => unknown): TestRequest => {
          const req: TestRequest = {};
          pending.push(() => {
            req.result = structuredClone(operation());
            req.onsuccess?.();
          });
          return req;
        };
        const table = (): TestTable => working.get(name)!;
        return {
          get: (key: unknown) => enqueue(() => table().rows.get(JSON.stringify(key))?.value),
          getKey: (key: unknown) => enqueue(() => table().rows.get(JSON.stringify(key))?.key),
          getAll: () => enqueue(() => [...table().rows.values()].map((row) => row.value)),
          getAllKeys: () => enqueue(() => [...table().rows.values()].map((row) => row.key)),
          put(value: unknown, explicitKey?: unknown) {
            assert.equal(mode, "readwrite");
            const copy = structuredClone(value);
            return enqueue(() => {
              if (failTable === name) {
                failTable = undefined;
                throw new Error("Injected " + name + " write failure");
              }
              const path = table().keyPath;
              const row = copy as TestRow;
              const key = path === undefined ? explicitKey :
                typeof path === "string" ? row[path] : path.map((field) => row[field]);
              assert.notEqual(key, undefined, "a stored row needs a key");
              table().rows.set(JSON.stringify(key), { key, value: copy });
              return key;
            });
          },
          delete(key: unknown) {
            assert.equal(mode, "readwrite");
            return enqueue(() => { table().rows.delete(JSON.stringify(key)); });
          },
          index(index: string) {
            return {
              getAll: (key: unknown) => enqueue(() => {
                const path = table().indexes.get(index);
                assert.ok(path, "index must exist");
                return [...table().rows.values()].map((row) => row.value as TestRow)
                  .filter((row) => row[path] === key);
              }),
            };
          },
        };
      },
    };
    transactions.push(() => {
      working = new Map(scope.map((name) => {
        assert.ok(tables.has(name), "object store must exist");
        return [name, structuredClone(tables.get(name)!)];
      }));
      const finish = (): void => {
        active = false;
        startNext();
      };
      const step = (): void => {
        try {
          const operation = pending.shift();
          if (operation) {
            operation();
            queueMicrotask(step);
          } else {
            if (mode === "readwrite") for (const [name, table] of working) tables.set(name, table);
            tx.oncomplete?.();
            finish();
          }
        } catch (error) {
          tx.error = error as Error;
          tx.onabort?.();
          finish();
        }
      };
      step();
    });
    startNext();
    return tx;
  };
  let initialized = false;
  const factory = {
    open() {
      const request: { result?: unknown; onupgradeneeded?: () => void; onsuccess?: () => void } = {};
      let closed = false;
      request.result = {
        createObjectStore(name: string, options?: { keyPath: string | string[] }) {
          assert.ok(!tables.has(name));
          const table: TestTable = { keyPath: options?.keyPath, indexes: new Map(), rows: new Map() };
          tables.set(name, table);
          return { createIndex: (index: string, path: string) => table.indexes.set(index, path) };
        },
        transaction(names: string | string[], mode: string) {
          assert.equal(closed, false, "database connection must be open");
          return transaction(names, mode);
        },
        close() { closed = true; },
      };
      queueMicrotask(() => {
        if (!initialized) {
          initialized = true;
          request.onupgradeneeded?.();
        }
        request.onsuccess?.();
      });
      return request;
    },
  } as unknown as IDBFactory;
  return { factory, failNextPut: (table) => { failTable = table; } };
}

test("IndexedDBStore CRUD clones rows and persists across connections", async (t) => {
  const { factory } = indexedDBFixture();
  const store = new IndexedDBStore("crud", factory);
  t.after(() => store.close());
  assert.equal(await store.getHost("missing"), undefined);
  assert.equal(await store.getConversation("missing"), undefined);
  assert.equal(await store.getMessage("missing"), undefined);
  assert.equal(await store.getVapidKey(), undefined);
  assert.equal(await store.hasSeen("missing"), false);
  const original = message();
  await store.putHost(host());
  await store.putContact(contact());
  await store.putConversation(room());
  await store.putMessage(original);
  await store.putVapidKey(vapid());
  await store.markSeen("event-one");
  original.receipts[0]!.reason = "mutated";
  const read = (await store.getMessage("event-one"))!;
  read.receipts.pop();
  assert.deepEqual(await store.getMessage("event-one"), message());
  assert.deepEqual(await store.listHosts(), [host()]);
  assert.deepEqual(await store.getHost("host-one"), host());
  assert.deepEqual(await store.listContacts(), [contact()]);
  assert.deepEqual(await store.listConversations(), [room()]);
  assert.deepEqual(await store.getConversation("room-one"), room());
  assert.deepEqual(await store.getVapidKey(), vapid());
  await store.putHost(host("host-one", { host_name: "Updated" }));
  await store.putContact({ ...contact(), session_label: "Updated" });
  await store.putConversation(room("room-one", { room_title: "Updated" }));
  await store.putMessage(message("event-one", { text: "Updated" }));
  await store.putVapidKey({ ...vapid(), vapid_public_key: "Updated" });
  await store.markSeen("event-one");
  store.close();
  const reopened = new IndexedDBStore("crud", factory);
  t.after(() => reopened.close());
  assert.equal((await reopened.listHosts()).length, 1);
  assert.equal((await reopened.getHost("host-one"))!.host_name, "Updated");
  assert.equal((await reopened.listContacts())[0]!.session_label, "Updated");
  assert.equal((await reopened.getConversation("room-one"))!.room_title, "Updated");
  assert.equal((await reopened.getMessage("event-one"))!.text, "Updated");
  assert.equal((await reopened.getVapidKey())!.vapid_public_key, "Updated");
  assert.equal(await reopened.hasSeen("event-one"), true);
  assert.deepEqual(await reopened.listSeenEvents(), ["event-one"]);
  await reopened.deleteHost("host-one");
  await reopened.deleteContact("host-one", "session-one");
  await reopened.deleteConversation("room-one");
  await reopened.deleteMessage("event-one");
  assert.deepEqual(await reopened.listHosts(), []);
  assert.deepEqual(await reopened.listContacts(), []);
  assert.deepEqual(await reopened.listConversations(), []);
  assert.deepEqual(await reopened.listMessages(), []);
});

test("IndexedDBStore compound contact keys and indexes isolate hosts and conversations", async (t) => {
  const store = new IndexedDBStore("indexes", indexedDBFixture().factory);
  t.after(() => store.close());
  const contacts = [contact("same", "host-one"), contact("same", "host-two"), contact("b:c", "a"), contact("c", "a:b")];
  for (const row of contacts) await store.putContact(row);
  assert.equal((await store.listContacts()).length, 4);
  assert.deepEqual(await store.listContacts("host-two"), [contacts[1]]);
  assert.deepEqual(await store.listContacts("absent"), []);
  await store.deleteContact("host-one", "same");
  assert.deepEqual(await store.listContacts("host-one"), []);
  assert.deepEqual(await store.listContacts("host-two"), [contacts[1]]);
  await store.putMessage(message("z", { ts: later }));
  await store.putMessage(message("b"));
  await store.putMessage(message("a"));
  await store.putMessage(message("other", { conv_id: "room-two" }));
  assert.deepEqual((await store.listMessages("room-one")).map((row) => row.event_id), ["a", "b", "z"]);
  assert.deepEqual((await store.listMessages()).map((row) => row.event_id), ["a", "b", "other", "z"]);
  assert.deepEqual(await store.listMessages("absent"), []);
  await store.putMessage(message("a", { conv_id: "room-two" }));
  assert.deepEqual((await store.listMessages("room-two")).map((row) => row.event_id), ["a", "other"]);
});

test("IndexedDBStore commitEvent dedupes concurrent delivery and rolls back aborted patches", async (t) => {
  const fixture = indexedDBFixture();
  const store = new IndexedDBStore("events", fixture.factory);
  t.after(() => store.close());
  const results = await Promise.all([
    store.commitEvent("event-one", { message: message(), conversation: room() }),
    store.commitEvent("event-one", { message: message("event-one", { text: "duplicate" }), conversation: room("room-one", { hop_count: 99 }) }),
  ]);
  assert.deepEqual(results, [true, false]);
  assert.equal(await store.hasSeen("event-one"), true);
  assert.deepEqual(await store.getMessage("event-one"), message());
  assert.deepEqual(await store.getConversation("room-one"), room());
  // Fail the final write, after both patch writes ran, to exercise rollback.
  fixture.failNextPut("seen_events");
  await assert.rejects(store.commitEvent("retry", {
    message: message("retry"), conversation: room("room-one", { hop_count: 3 }),
  }), /Injected seen_events write failure/);
  assert.equal(await store.hasSeen("retry"), false);
  assert.equal(await store.getMessage("retry"), undefined);
  assert.deepEqual(await store.getConversation("room-one"), room());
  assert.deepEqual(await store.listSeenEvents(), ["event-one"]);
  assert.equal(await store.commitEvent("retry", { message: message("retry"), conversation: room("room-one", { hop_count: 3 }) }), true);
  assert.equal((await store.getConversation("room-one"))!.hop_count, 3);
  assert.equal(await store.hasSeen("retry"), true);
  assert.deepEqual(await store.getMessage("retry"), message("retry"));
  assert.equal(await store.commitEvent("marker-only", {}), true);
  assert.equal(await store.commitEvent("marker-only", { message: message("unwanted") }), false);
  assert.equal(await store.getMessage("unwanted"), undefined);
});
